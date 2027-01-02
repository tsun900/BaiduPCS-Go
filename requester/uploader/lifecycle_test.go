package uploader

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qjfoidnh/BaiduPCS-Go/baidupcs/pcserror"
	"github.com/qjfoidnh/BaiduPCS-Go/requester/rio"
	"github.com/qjfoidnh/BaiduPCS-Go/requester/transfer"
)

type memoryFile struct{ *bytes.Reader }

func (f memoryFile) Len() int64 { return f.Size() }

type fakeUpload struct {
	send   func(context.Context, int, int64, rio.ReaderLen64) (string, error)
	merged map[int]string
}

func (f *fakeUpload) Precreate() (string, pcserror.Error) { return "local", nil }
func (f *fakeUpload) TmpFile(ctx context.Context, _ string, _ string, i int, off int64, r rio.ReaderLen64) (string, error) {
	return f.send(ctx, i, off, r)
}
func (f *fakeUpload) CreateSuperFile(_, _, _ string, _ int64, m map[int]string) error {
	f.merged = m
	return nil
}

func TestUploadRetryAndResume(t *testing.T) {
	data := testBytes()
	var retry atomic.Bool
	server := &fakeUpload{}
	u := NewMultiUploader(server, memoryFile{bytes.NewReader(data)}, &MultiUploaderConfig{Parallel: 4, BlockSize: 8192}, "/file")
	state := &InstanceState{BlockList: SplitBlock(int64(len(data)), 8192), Uploadid: "abc"}
	state.BlockList[0].CheckSum = "done"
	u.SetInstanceState(state)
	server.send = func(ctx context.Context, i int, off int64, r rio.ReaderLen64) (string, error) {
		if i == 0 {
			t.Error("completed block sent again")
		}
		if i == 1 && retry.CompareAndSwap(false, true) {
			_, _ = r.Read(make([]byte, 5))
			return "", errors.New("retry")
		}
		if u.InstanceState().Uploadid != "abc" {
			t.Error("lost upload id")
		}
		got, err := io.ReadAll(r)
		if err != nil || !bytes.Equal(got, data[off:off+r.Len()]) {
			t.Errorf("bad block %d: %v", i, err)
		}
		return fmt.Sprint(i), nil
	}
	u.Execute()
	if !retry.Load() || server.merged[0] != "done" || len(server.merged) != len(state.BlockList) {
		t.Fatal(server.merged)
	}
}

func testBytes() []byte { return bytes.Repeat([]byte("sample data 01234"), 12003) }

func TestBlockSeek(t *testing.T) {
	data := testBytes()
	r := NewBufioSplitUnit(bytes.NewReader(data), transfer.Range{End: int64(len(data))}, nil, nil)
	if _, err := r.Read(make([]byte, 7)); err != nil {
		t.Fatal(err)
	}
	if pos, err := r.Seek(0, io.SeekCurrent); err != nil || pos != 7 {
		t.Fatal(pos, err)
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(r)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatal("stale prefetch", err)
	}
}

func TestCancelUploadWaitsForWorkers(t *testing.T) {
	entered := make(chan struct{}, 4)
	var active atomic.Int32
	server := &fakeUpload{send: func(ctx context.Context, _ int, _ int64, _ rio.ReaderLen64) (string, error) {
		active.Add(1)
		defer active.Add(-1)
		entered <- struct{}{}
		<-ctx.Done()
		return "", ctx.Err()
	}}
	u := NewMultiUploader(server, memoryFile{bytes.NewReader(testBytes())}, &MultiUploaderConfig{Parallel: 4, BlockSize: 1024}, "/file")
	done := make(chan struct{})
	go func() { defer close(done); u.Execute() }()
	for range 4 {
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatal("blocked starting upload")
		}
	}
	u.Cancel()
	u.Cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("blocked cancel")
	}
	if active.Load() != 0 || server.merged != nil {
		t.Fatal("worker outlived cancellation or merge ran")
	}
}

func TestGracefulStop(t *testing.T) {
	server := &fakeUpload{}
	u := NewMultiUploader(server, memoryFile{bytes.NewReader(testBytes())}, &MultiUploaderConfig{Parallel: 1, BlockSize: 1024}, "/file")
	var calls atomic.Int32
	server.send = func(context.Context, int, int64, rio.ReaderLen64) (string, error) {
		calls.Add(1)
		u.GracefulStop()
		return "saved", nil
	}
	u.Execute()
	if calls.Load() != 1 || server.merged != nil || u.InstanceState().BlockList[0].CheckSum != "saved" {
		t.Fatal("graceful stop lost progress")
	}
}

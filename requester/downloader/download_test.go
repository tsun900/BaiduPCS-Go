package downloader

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qjfoidnh/BaiduPCS-Go/requester/rio"
	"github.com/qjfoidnh/BaiduPCS-Go/requester/transfer"
)

func TestRandomNumber(t *testing.T) {
	for range 100 {
		if n := RandomNumber(5, 0); n < 0 || n >= 5 {
			t.Fatal(n)
		}
	}
	if RandomNumber(3, 3) != 3 {
		t.Fatal("equal bounds")
	}
}

func testData() []byte {
	data := make([]byte, 1048589)
	for i := range data {
		data[i] = byte(i*31 + i/317)
	}
	return data
}

func TestParallelDownloads(t *testing.T) {
	data := testData()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "test.bin", time.Time{}, bytes.NewReader(data))
	}))
	defer srv.Close()
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			dst := make([]byte, len(data))
			cfg := &Config{MaxParallel: 1 + i%4, CacheSize: 4096 << uint(i%5), Mode: transfer.RangeGenMode(i % 2)}
			d := NewDownloader(srv.URL, rio.NewBuffer(dst), cfg)
			d.OnDownloadStatusEvent(func(s transfer.DownloadStatuser, _ func(RangeWorkerFunc)) { _ = s.TimeLeft() })
			if err := d.Execute(); err != nil || !bytes.Equal(dst, data) {
				t.Errorf("download %d mismatch: %v", i, err)
			}
		}()
	}
	wg.Wait()
}

type shortWriter struct{}

func (shortWriter) WriteAt(p []byte, _ int64) (int, error) { return len(p) - 1, nil }
func TestDownloadErrors(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/missing" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte("hello"))
	}))
	defer s.Close()
	if err := NewDownloader(s.URL, shortWriter{}, nil).Execute(); !errors.Is(err, io.ErrShortWrite) {
		t.Fatal(err)
	}
	if err := NewDownloader(s.URL+"/missing", nil, nil).Execute(); err == nil {
		t.Fatal("accepted 404")
	}
}

func TestCancelResume(t *testing.T) {
	data := testData()
	var blocked atomic.Bool
	var resumed atomic.Bool
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if blocked.CompareAndSwap(false, true) {
			w.Header().Set("Content-Length", "1048589")
			w.Write(data[:32768])
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		if r.Header.Get("Range") != "" {
			resumed.Store(true)
		}
		http.ServeContent(w, r, "test.bin", time.Time{}, bytes.NewReader(data))
	}))
	defer s.Close()
	cfg := &Config{MaxParallel: 1, CacheSize: 4096, InstanceStatePath: filepath.Join(t.TempDir(), "state")}
	dst := make([]byte, len(data))
	wrote := make(chan struct{}, 1)
	d := NewDownloader(s.URL, notifyWriter{rio.NewBuffer(dst), wrote}, cfg)
	result := make(chan error, 1)
	go func() { result <- d.Execute() }()
	select {
	case <-wrote:
	case <-time.After(3 * time.Second):
		d.Cancel()
		t.Fatal("no data")
	}
	d.Pause()
	d.Resume()
	d.Cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if info, err := os.Stat(cfg.InstanceStatePath); err != nil || info.Size() == 0 {
		t.Fatal("no checkpoint", err)
	}
	if err := NewDownloader(s.URL, rio.NewBuffer(dst), cfg).Execute(); err != nil {
		t.Fatal(err)
	}
	if !resumed.Load() || !bytes.Equal(dst, data) {
		t.Fatal("invalid resume")
	}
	if _, err := os.Stat(cfg.InstanceStatePath); !os.IsNotExist(err) {
		t.Fatal("checkpoint left after success")
	}
}

type notifyWriter struct {
	io.WriterAt
	wrote chan struct{}
}

func (w notifyWriter) WriteAt(p []byte, off int64) (int, error) {
	n, err := w.WriterAt.WriteAt(p, off)
	select {
	case w.wrote <- struct{}{}:
	default:
	}
	return n, err
}

func TestCheckpointFormats(t *testing.T) {
	for _, format := range []InstanceStateStorageFormat{InstanceStateStorageFormatJSON, InstanceStateStorageFormatProto3} {
		f, err := os.CreateTemp(t.TempDir(), "resume")
		if err != nil {
			t.Fatal(err)
		}
		state := NewInstanceState(f, format)
		status := transfer.NewDownloadStatus()
		status.SetTotalSize(55)
		status.SetRangeListGen(transfer.NewRangeListGenBlockSize(55, 40, 20))
		state.Put(&transfer.DownloadInstanceInfo{DownloadStatus: status, Ranges: transfer.RangeList{&transfer.Range{Begin: 3, End: 20}, &transfer.Range{Begin: 24, End: 40}}})
		got, err := state.load()
		if err != nil || got.DownloadStatus.Downloaded() != 7 || got.DownloadStatus.RangeListGen().LoadBegin() != 40 {
			t.Fatal(got, err)
		}
		if err := f.Truncate(1); err != nil {
			t.Fatal(err)
		}
		if _, err := state.load(); err == nil {
			t.Fatal("invalid checkpoint accepted")
		}
		if err := state.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestUnknownLengthAndEmpty(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/stream" {
			w.(http.Flusher).Flush()
			w.Write([]byte("stream"))
		}
	}))
	defer s.Close()
	for _, name := range []string{"", "stream"} {
		dst := make([]byte, len(name))
		if err := NewDownloader(s.URL+"/"+name, rio.NewBuffer(dst), nil).Execute(); err != nil || string(dst) != name {
			t.Fatal(name, err)
		}
	}
}

func TestInvalidRangeRejected(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Range", "bytes 1-4/4")
		w.WriteHeader(http.StatusPartialContent)
		w.Write([]byte("oops"))
	}))
	defer s.Close()
	d := NewDownloader(s.URL, rio.NewBuffer(make([]byte, 4)), nil)
	d.SetFileContentLength(4)
	if err := d.Execute(); err == nil {
		t.Fatal("wrong offset accepted")
	}
}

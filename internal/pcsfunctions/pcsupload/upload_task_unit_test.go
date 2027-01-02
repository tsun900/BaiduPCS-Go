package pcsupload

import (
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qjfoidnh/BaiduPCS-Go/baidupcs"
	"github.com/qjfoidnh/BaiduPCS-Go/pcsutil/checksum"
	"github.com/qjfoidnh/BaiduPCS-Go/pcsutil/taskframework"
)

func attachTaskInfo(unit *UploadTaskUnit) {
	executor := taskframework.NewTaskExecutor()
	executor.Append(unit, 0)
}

func TestRunReportsOversizedFileAsFailure(t *testing.T) {
	unit := &UploadTaskUnit{
		LocalFileChecksum: &checksum.LocalFileChecksum{
			LocalFileMeta: checksum.LocalFileMeta{
				Path:   "too-large.mp4",
				Length: baidupcs.MaxUploadSize + 1,
			},
		},
	}
	attachTaskInfo(unit)

	result := unit.Run()

	if result == nil || result.Succeed || result.Err == nil {
		t.Fatalf("expected explicit failure result, got %#v", result)
	}
}

func TestRunReportsUnreadableFileAsFailure(t *testing.T) {
	unit := &UploadTaskUnit{
		LocalFileChecksum: checksum.NewLocalFileChecksum(
			filepath.Join(t.TempDir(), "missing.mp4"),
			int(baidupcs.SliceMD5Size),
		),
	}
	attachTaskInfo(unit)

	result := unit.Run()

	if result == nil || result.Succeed || result.Err == nil {
		t.Fatalf("expected explicit failure result, got %#v", result)
	}
}

func TestJustGoonReturnsPreparedFailure(t *testing.T) {
	prepared := &taskframework.TaskUnitRunResult{
		ResultMessage: "目标文件大小超过剩余空间",
		Err:           errors.New("insufficient space"),
	}
	unit := &UploadTaskUnit{
		LocalFileChecksum: &checksum.LocalFileChecksum{},
		Step:              JustGoon,
		prepareResult:     prepared,
	}
	attachTaskInfo(unit)

	result := unit.runPreparedStep()

	if result != prepared {
		t.Fatalf("expected prepared result, got %#v", result)
	}
}

func TestLargeUploadPreflight(t *testing.T) {
	for _, tt := range []struct {
		name, quota string
		want        StepUpload
	}{
		{"enough", "1073741824", StepUploadRapidUpload}, {"full", "128", JustGoon},
	} {
		t.Run(tt.name, func(t *testing.T) {
			pcs := baidupcs.NewPCS(1, "")
			var arrivals atomic.Int32
			ready := make(chan struct{})
			pcs.GetClient().Transport = routeTransport(func(r *http.Request) (*http.Response, error) {
				if arrivals.Add(1) == 2 {
					close(ready)
				}
				select {
				case <-ready:
				case <-time.After(2 * time.Second):
					t.Error("quota and directory checks did not overlap")
				}
				body := "{\"list\":[],\"errno\":0}"
				if strings.HasSuffix(r.URL.Path, "/quota") {
					body = "{\"quota\":" + tt.quota + ",\"used\":0}"
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
			})
			unit := &UploadTaskUnit{PCS: pcs, SavePath: "/sample/data.bin", UploadingDatabase: &UploadingDatabase{}, LocalFileChecksum: &checksum.LocalFileChecksum{LocalFileMeta: checksum.LocalFileMeta{Path: "data.bin", Length: 1 << 30}}}
			attachTaskInfo(unit)
			dir := unit.prepareFile()
			if dir == nil || dir.err != nil || arrivals.Load() != 2 || unit.Step != tt.want {
				t.Fatalf("dir=%+v requests=%d step=%d", dir, arrivals.Load(), unit.Step)
			}
		})
	}
}

func TestSkipExistingBeforeReadingFile(t *testing.T) {
	unit := &UploadTaskUnit{Policy: baidupcs.SkipPolicy, panFile: "sample.bin", SavePath: "/sample.bin", LocalFileChecksum: &checksum.LocalFileChecksum{}}
	attachTaskInfo(unit)
	more, result := unit.rapidUpload(&uploadDirectory{files: baidupcs.FileDirectoryList{&baidupcs.FileDirectory{Filename: "sample.bin"}}})
	if more || !result.Succeed || result.Err != nil {
		t.Fatalf("unexpected skip result: %+v", result)
	}
}

func TestFailedHashJoinsLookup(t *testing.T) {
	pcs := baidupcs.NewPCS(1, "")
	var calls atomic.Int32
	pcs.GetClient().Transport = routeTransport(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("{\"errno\":-1}"))}, nil
	})
	unit := &UploadTaskUnit{PCS: pcs, LocalFileChecksum: &checksum.LocalFileChecksum{LocalFileMeta: checksum.LocalFileMeta{Length: 1 << 30}}}
	attachTaskInfo(unit)
	more, result := unit.rapidUpload(&uploadDirectory{})
	if more || result.Succeed || !errors.Is(result.Err, checksum.ErrFileIsNil) || calls.Load() != 1 {
		t.Fatalf("calls=%d result=%+v", calls.Load(), result)
	}
}

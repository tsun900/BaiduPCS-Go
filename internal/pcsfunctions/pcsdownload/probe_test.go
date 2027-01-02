package pcsdownload

import (
	"bytes"
	"github.com/qjfoidnh/BaiduPCS-Go/baidupcs"
	"github.com/qjfoidnh/BaiduPCS-Go/requester"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/qjfoidnh/BaiduPCS-Go/requester/downloader"
	"github.com/qjfoidnh/BaiduPCS-Go/requester/rio"
	"github.com/qjfoidnh/BaiduPCS-Go/requester/transfer"
)

func TestProbeContinuesWithoutRereadingPrefix(t *testing.T) {
	data := bytes.Repeat([]byte("abcdefghijk"), 80001)
	var mu sync.Mutex
	var ranges []string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		ranges = append(ranges, r.Header.Get("Range"))
		mu.Unlock()
		http.ServeContent(w, r, "test.bin", time.Time{}, bytes.NewReader(data))
	}))
	defer s.Close()
	dst := make([]byte, len(data))
	d := downloader.NewDownloader(s.URL, rio.NewBuffer(dst), &downloader.Config{MaxParallel: 1, Mode: transfer.RangeGenMode_BlockSize, CacheSize: 65536})
	d.SetDURLCheckFunc(BaiduPCSURLCheckFunc)
	if err := d.Execute(); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !bytes.Equal(dst, data) || len(ranges) != 5 || ranges[0] != "bytes=0-32767" || ranges[1] != "bytes=32768-262143" {
		t.Fatal(ranges)
	}
}

func TestSingleWorkerDownloadPlan(t *testing.T) {
	for _, tc := range []struct {
		name           string
		parallel       int
		rate           int64
		resume, reject bool
		first          string
		requests       int
	}{
		{"whole", 1, 0, false, false, "bytes=0-1048575", 1},
		{"parallel", 2, 0, false, false, "bytes=0-32767", 5},
		{"limited", 1, 1 << 30, false, false, "bytes=0-32767", 5},
		{"rejected", 1, 0, false, true, "bytes=0-1048575", 6},
		{"checkpoint", 1, 0, true, false, "bytes=0-32767", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := bytes.Repeat([]byte("abcdefgh"), 1<<17)
			cfg := &downloader.Config{MaxParallel: tc.parallel, CacheSize: 65536, MaxRate: tc.rate, Mode: transfer.RangeGenMode_BlockSize, BlockSize: baidupcs.InitRangeSize}
			if tc.resume {
				cfg.InstanceStatePath = filepath.Join(t.TempDir(), "resume")
				if err := os.WriteFile(cfg.InstanceStatePath, []byte("existing"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			dtu := DownloadTaskUnit{Cfg: cfg, DownloadMode: DownloadModeLocate, FileInfo: &baidupcs.FileDirectory{Size: int64(len(data))}}
			plan, check := dtu.downloadPlan()
			var mu sync.Mutex
			var ranges []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				span := r.Header.Get("Range")
				mu.Lock()
				ranges = append(ranges, span)
				mu.Unlock()
				if tc.reject && span == tc.first {
					w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
					return
				}
				http.ServeContent(w, r, "test.bin", time.Time{}, bytes.NewReader(data))
			}))
			defer srv.Close()
			if tc.resume {
				client := requester.NewHTTPClient()
				defer client.CloseIdleConnections()
				_, resp, err := check(client, srv.URL)
				if err != nil {
					t.Fatal(err)
				}
				resp.Body.Close()
			} else {
				dst := make([]byte, len(data))
				d := downloader.NewDownloader(srv.URL, rio.NewBuffer(dst), plan)
				d.SetDURLCheckFunc(check)
				if err := d.Execute(); err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(dst, data) {
					t.Fatal("corrupt download")
				}
			}
			mu.Lock()
			defer mu.Unlock()
			if len(ranges) == 0 || ranges[0] != tc.first || tc.requests > 0 && len(ranges) != tc.requests {
				t.Fatal(ranges)
			}
			if cfg.BlockSize != baidupcs.InitRangeSize {
				t.Fatal("shared configuration changed")
			}
		})
	}
}

func TestLargeDownloadStillAllowsRouteChanges(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Requested-Range", r.Header.Get("Range"))
		w.Header().Set("x-bs-file-size", "134217728")
		w.Header().Set("Content-Length", "4194304")
		w.WriteHeader(http.StatusPartialContent)
	}))
	defer srv.Close()
	for _, tc := range []struct {
		workers int
		limit   int64
	}{{1, 16 << 20}, {8, 8 << 20}, {16, 8 << 20}} {
		dtu := DownloadTaskUnit{Cfg: &downloader.Config{MaxParallel: tc.workers, Mode: transfer.RangeGenMode_BlockSize, IsTest: true}, FileInfo: &baidupcs.FileDirectory{Size: 128 << 20}}
		cfg, check := dtu.downloadPlan()
		client := requester.NewHTTPClient()
		defer client.CloseIdleConnections()
		_, resp, err := check(client, srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		first := resp.Header.Get("X-Requested-Range")
		if cfg.MaxRangeSize != tc.limit || cfg.BlockSize != 4<<20 {
			t.Fatalf("range plan: %+v", cfg)
		}
		if first != "bytes=0-4194303" {
			t.Fatal(first)
		}
	}
}

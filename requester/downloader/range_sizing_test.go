package downloader

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/qjfoidnh/BaiduPCS-Go/requester/rio"
	"github.com/qjfoidnh/BaiduPCS-Go/requester/transfer"
)

func TestRangeSizing(t *testing.T) {
	s := rangeSizing{base: 4, limit: 16, next: 4}
	for _, tc := range []struct {
		seconds int
		ok      bool
		want    int64
	}{
		{4, true, 8}, {5, true, 8}, {1, true, 16}, {2, true, 16}, {10, true, 16}, {11, true, 8}, {1, false, 4}, {15, true, 4},
	} {
		s.observe(time.Duration(tc.seconds)*time.Second, tc.ok)
		if s.next != tc.want {
			t.Fatalf("%+v got %d", tc, s.next)
		}
	}
}

type checkpointWriter struct {
	io.WriterAt
	end     int64
	reached chan struct{}
}

func (w checkpointWriter) WriteAt(b []byte, off int64) (int, error) {
	n, err := w.WriterAt.WriteAt(b, off)
	if off+int64(n) == w.end {
		close(w.reached)
	}
	return n, err
}

func TestAdaptiveRanges(t *testing.T) {
	const block = 256 << 10
	const partial = 32 << 10
	data := testData()
	for _, tt := range []struct {
		name   string
		reject int
		resume bool
		want   []int
	}{
		{"grow", 0, false, []int{2 * block, block + 13}},
		{"bad request", 400, false, []int{2 * block, block, block, block, 13}},
		{"refused", 416, false, []int{2 * block, block, block, block, 13}},
		{"capped", 206, false, []int{2 * block, block, block, block, 13}},
		{"resume", 0, true, []int{2 * block, block, block - partial, block, 13}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var mu sync.Mutex
			var spans []int
			blocked := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if header := r.Header.Get("Range"); header != "" {
					var start, last int
					if _, err := fmt.Sscanf(header, "bytes=%d-%d", &start, &last); err != nil {
						t.Error(err)
						http.Error(w, "bad range", 400)
						return
					}
					length := last + 1 - start
					mu.Lock()
					spans = append(spans, length)
					first := len(spans) == 1
					mu.Unlock()
					if first && tt.resume {
						w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, last, len(data)))
						w.Header().Set("Content-Length", fmt.Sprint(length))
						w.WriteHeader(http.StatusPartialContent)
						w.Write(data[start : start+partial])
						w.(http.Flusher).Flush()
						<-r.Context().Done()
						return
					}
					if length > block && tt.reject != 0 {
						if tt.reject == 206 {
							r.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, start+block-1))
						} else {
							w.WriteHeader(tt.reject)
							return
						}
					}
				}
				http.ServeContent(w, r, "sample", time.Time{}, bytes.NewReader(data))
			}))
			defer srv.Close()
			cfg := &Config{MaxParallel: 1, Mode: transfer.RangeGenMode_BlockSize, MaxRangeSize: 4 * block, InstanceStatePath: filepath.Join(t.TempDir(), "resume")}
			dst := make([]byte, len(data))
			if tt.resume {
				d := NewDownloader(srv.URL, checkpointWriter{rio.NewBuffer(dst), block + partial, blocked}, cfg)
				done := make(chan error, 1)
				go func() { done <- d.Execute() }()
				select {
				case <-blocked:
				case <-time.After(4 * time.Second):
					d.Cancel()
					t.Fatal("did not request larger range")
				}
				d.Cancel()
				if err := <-done; !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
				cfg.MaxRangeSize = 0
			}
			if err := NewDownloader(srv.URL, rio.NewBuffer(dst), cfg).Execute(); err != nil {
				t.Fatal(err)
			}
			mu.Lock()
			defer mu.Unlock()
			if !slices.Equal(spans, tt.want) || !bytes.Equal(dst, data) {
				t.Fatalf("spans %v want %v, match=%t", spans, tt.want, bytes.Equal(dst, data))
			}
		})
	}
}

func TestParallelAdaptiveRanges(t *testing.T) {
	const base = 256 << 10
	data := make([]byte, 4<<20+39)
	for i := range data {
		data[i] = byte(i/397 + i/65537)
	}
	for _, reject := range []bool{false, true} {
		t.Run(fmt.Sprintf("reject=%v", reject), func(t *testing.T) {
			var mu sync.Mutex
			var large, small int
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if header := r.Header.Get("Range"); header != "" {
					var begin, end int
					if _, err := fmt.Sscanf(header, "bytes=%d-%d", &begin, &end); err != nil {
						t.Error(err)
						http.Error(w, "range", 400)
						return
					}
					enlarged := end-begin+1 > base
					mu.Lock()
					if enlarged {
						large++
					} else {
						small++
					}
					mu.Unlock()
					if enlarged && reject {
						w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
						return
					}
				}
				http.ServeContent(w, r, "sample", time.Time{}, bytes.NewReader(data))
			}))
			defer srv.Close()
			cfg := &Config{MaxParallel: 2, Mode: transfer.RangeGenMode_BlockSize, MaxRangeSize: 2 * base}
			dst := make([]byte, len(data))
			if err := NewDownloader(srv.URL, rio.NewBuffer(dst), cfg).Execute(); err != nil {
				t.Fatal(err)
			}
			mu.Lock()
			defer mu.Unlock()
			if large == 0 || small == 0 || (reject && large > 2) || !bytes.Equal(dst, data) {
				t.Fatalf("large=%d small=%d match=%v", large, small, bytes.Equal(dst, data))
			}
		})
	}
}

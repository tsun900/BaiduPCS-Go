package pcsdownload

import (
	"bytes"
	"net/http"
	"net/http/httptest"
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

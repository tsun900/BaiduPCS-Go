package benchmark

import (
	"bytes"
	"github.com/qjfoidnh/BaiduPCS-Go/internal/pcsfunctions/pcsdownload"
	"github.com/qjfoidnh/BaiduPCS-Go/requester/transfer"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/qjfoidnh/BaiduPCS-Go/pcsutil/checksum"
	"github.com/qjfoidnh/BaiduPCS-Go/requester/downloader"
	"github.com/qjfoidnh/BaiduPCS-Go/requester/rio"
)

func BenchmarkChecksum(b *testing.B) {
	for _, tc := range []struct {
		name        string
		size, flags int
	}{
		{"Small", 4096, 7}, {"Prefix", 32 << 20, checksum.CHECKSUM_SLICE_MD5}, {"Full", 32 << 20, 7}, {"Blocks", 32 << 20, 0},
	} {
		b.Run(tc.name, func(b *testing.B) {
			path := filepath.Join(b.TempDir(), "input")
			if err := os.WriteFile(path, bytes.Repeat([]byte("abcd"), tc.size/4), 0600); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				f := checksum.NewLocalFileChecksum(path, 256<<10)
				if err := f.OpenPath(); err != nil {
					b.Fatal(err)
				}
				var err error
				if tc.flags == 0 {
					err = f.CalculateChunkedSum(4 << 20)
				} else {
					err = f.Sum(tc.flags)
				}
				if closeErr := f.Close(); closeErr != nil {
					b.Fatal(closeErr)
				}
				if err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkDownload(b *testing.B) { benchmarkDownload(b, false) }
func BenchmarkPCSProbe(b *testing.B) { benchmarkDownload(b, true) }
func benchmarkDownload(b *testing.B, probe bool) {
	data := bytes.Repeat([]byte("0123456789abcdef"), 65536)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if probe {
			w.Header().Set("x-bs-file-size", strconv.Itoa(len(data)))
		}
		http.ServeContent(w, r, "data.bin", time.Time{}, bytes.NewReader(data))
	}))
	defer s.Close()
	dir := b.TempDir()
	b.ReportAllocs()
	b.SetBytes(int64(len(data)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		dst := make([]byte, len(data))
		cfg := &downloader.Config{MaxParallel: 4, CacheSize: 65536, InstanceStatePath: filepath.Join(dir, "resume")}
		if probe {
			cfg.Mode = transfer.RangeGenMode_BlockSize
			cfg.MaxParallel = 1
		}
		d := downloader.NewDownloader(s.URL, rio.NewBuffer(dst), cfg)
		if probe {
			d.SetDURLCheckFunc(pcsdownload.BaiduPCSURLCheckFunc)
		}
		if err := d.Execute(); err != nil {
			b.Fatal(err)
		}
		if !bytes.Equal(dst, data) {
			b.Fatal("corrupt download")
		}
	}
}

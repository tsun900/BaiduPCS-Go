package checksum_test

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"hash/crc32"
	"os"
	"path/filepath"
	"testing"

	"github.com/qjfoidnh/BaiduPCS-Go/pcsutil/checksum"
)

func TestChecksum(t *testing.T) {
	for _, size := range []int{0, 1, 4096, 256<<10 - 1, 256 << 10, 256<<10 + 1, 1<<20 + 19} {
		data := bytes.Repeat([]byte("abcdefg"), size/7+1)[:size]
		name := filepath.Join(t.TempDir(), "input")
		if err := os.WriteFile(name, data, 0600); err != nil {
			t.Fatal(err)
		}
		whole, prefix := md5.Sum(data), md5.Sum(data[:min(len(data), 256<<10)])
		for flags := 1; flags < 8; flags++ {
			f, err := checksum.GetFileSum(name, flags)
			if err != nil {
				t.Fatal(err)
			}
			if flags&checksum.CHECKSUM_MD5 != 0 && !bytes.Equal(f.MD5, whole[:]) || flags&checksum.CHECKSUM_SLICE_MD5 != 0 && !bytes.Equal(f.SliceMD5, prefix[:]) || flags&checksum.CHECKSUM_CRC32 != 0 && f.CRC32 != crc32.ChecksumIEEE(data) {
				t.Fatalf("size=%d flags=%d", size, flags)
			}
		}
		f := checksum.NewLocalFileChecksum(name, 0)
		if err := f.OpenPath(); err != nil {
			t.Fatal(err)
		}
		const chunk = 131073
		if err := f.CalculateChunkedSum(chunk); err != nil {
			t.Fatal(err)
		}
		if len(f.BlocksList) != (size+chunk-1)/chunk {
			t.Fatal("block count")
		}
		for i, s := range f.BlocksList {
			sum := md5.Sum(data[i*chunk : min((i+1)*chunk, size)])
			if s != hex.EncodeToString(sum[:]) {
				t.Fatal("block order or digest", i)
			}
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestChangedFile(t *testing.T) {
	name := filepath.Join(t.TempDir(), "input")
	if err := os.WriteFile(name, make([]byte, 1<<20), 0600); err != nil {
		t.Fatal(err)
	}
	f := checksum.NewLocalFileChecksum(name, 0)
	if err := f.OpenPath(); err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := os.Truncate(name, 3); err != nil {
		t.Fatal(err)
	}
	if f.Sum(7) == nil || f.CalculateChunkedSum(4096) == nil || f.BlocksList != nil {
		t.Fatal("truncation not detected")
	}
	if f.CalculateChunkedSum(0) == nil {
		t.Fatal("zero block size")
	}
}

// Package checksum 校验本地文件包
package checksum

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"github.com/qjfoidnh/BaiduPCS-Go/pcsutil/converter"
	"hash/crc32"
	"io"
	"os"
	"runtime"
	"sync"
)

const (
	// DefaultBufSize 默认的bufSize
	DefaultBufSize = int(1 * converter.MB)
)

const (
	// CHECKSUM_MD5 获取文件的 md5 值
	CHECKSUM_MD5 int = 1 << iota
	// CHECKSUM_SLICE_MD5 获取文件前 sliceSize 切片的 md5 值
	CHECKSUM_SLICE_MD5
	// CHECKSUM_CRC32 获取文件的 crc32 值
	CHECKSUM_CRC32
)

type (
	// LocalFileMeta 本地文件元信息
	LocalFileMeta struct {
		Path       string   `json:"path"`      // 本地路径
		Length     int64    `json:"length"`    // 文件大小
		SliceMD5   []byte   `json:"slicemd5"`  // 文件前 requiredSliceLen (256KB) 切片的 md5 值
		BlocksList []string `json:"blocklist"` // 文件分块计算md5的切片
		MD5        []byte   `json:"md5"`       // 文件的 md5
		CRC32      uint32   `json:"crc32"`     // 文件的 crc32
		ModTime    int64    `json:"modtime"`   // 修改日期
	}

	// LocalFileChecksum 校验本地文件
	LocalFileChecksum struct {
		LocalFileMeta
		bufSize   int
		sliceSize int
		file      *os.File // 文件
	}
)

func NewLocalFileChecksum(localPath string, sliceSize int) *LocalFileChecksum {
	return NewLocalFileChecksumWithBufSize(localPath, DefaultBufSize, sliceSize)
}

func NewLocalFileChecksumWithBufSize(localPath string, bufSize, sliceSize int) *LocalFileChecksum {
	return &LocalFileChecksum{
		LocalFileMeta: LocalFileMeta{
			Path: localPath,
		},
		bufSize:   bufSize,
		sliceSize: sliceSize,
	}
}

// OpenPath 检查文件状态并获取文件的大小 (Length)
func (lfc *LocalFileChecksum) OpenPath() error {
	if lfc.file != nil {
		lfc.file.Close()
	}

	var err error
	lfc.file, err = os.Open(lfc.Path)
	if err != nil {
		return err
	}

	info, err := lfc.file.Stat()
	if err != nil {
		lfc.Close()
		return err
	}

	lfc.Length = info.Size()
	lfc.ModTime = info.ModTime().Unix()
	return nil
}

// GetFile 获取文件
func (lfc *LocalFileChecksum) GetFile() *os.File {
	return lfc.file
}

// Close 关闭文件
func (lfc *LocalFileChecksum) Close() error {
	if lfc.file == nil {
		return ErrFileIsNil
	}

	err := lfc.file.Close()
	lfc.file = nil
	return err
}

func (lfc *LocalFileChecksum) GetSliceDataContent(offset, length int64) (dataContent []byte, readLength int64, err error) {
	if lfc.file == nil {
		return nil, 0, ErrFileIsNil
	}
	if offset < 0 || length < 0 {
		return nil, 0, os.ErrInvalid
	}
	length = min(length, max(0, lfc.Length-offset))
	dataContent = make([]byte, length)
	ret, err := lfc.file.ReadAt(dataContent, offset)
	if err != nil && err != io.EOF {
		return
	}
	readLength = int64(ret)
	dataContent = dataContent[:ret]
	return dataContent, readLength, nil
}

// Sum reads the statted span once. ReadAt leaves the upload cursor untouched.
func (lfc *LocalFileChecksum) Sum(flags int) error {
	if lfc.file == nil {
		return ErrFileIsNil
	}
	full, prefix, crc := flags&CHECKSUM_MD5 != 0, flags&CHECKSUM_SLICE_MD5 != 0, flags&CHECKSUM_CRC32 != 0
	if !full && !prefix && !crc {
		return nil
	}
	prefixSize := lfc.sliceSize
	if prefixSize <= 0 {
		prefixSize = DefaultBufSize
	}
	boundary := min(lfc.Length, int64(prefixSize))
	end := lfc.Length
	if !full && !crc {
		end = boundary
	}
	size := lfc.bufSize
	if size <= 0 || size == DefaultBufSize {
		size = 128 << 10
	}
	buf := make([]byte, min(int64(size), end))
	h := md5.New()
	var slice []byte
	var sum uint32
	for pos := int64(0); pos < end; {
		next := min(end, pos+int64(len(buf)))
		if prefix && pos < boundary {
			next = min(next, boundary)
		}
		data := buf[:next-pos]
		if _, err := lfc.file.ReadAt(data, pos); err != nil {
			return err
		}
		if full || (prefix && pos < boundary) {
			h.Write(data)
		}
		if crc {
			sum = crc32.Update(sum, crc32.IEEETable, data)
		}
		if prefix && next == boundary {
			slice = h.Sum(nil)
		}
		pos = next
	}
	if full {
		lfc.MD5 = h.Sum(nil)
	}
	if prefix {
		if boundary == 0 {
			slice = h.Sum(nil)
		}
		lfc.SliceMD5 = slice
	}
	if crc {
		lfc.CRC32 = sum
	}
	return nil
}

// CalculateChunkedSum computes ordered block digests with bounded worker memory.
func (lfc *LocalFileChecksum) CalculateChunkedSum(chunkSize int64) error {
	if chunkSize <= 0 {
		return fmt.Errorf("invalid block size: %d", chunkSize)
	}
	if lfc.file == nil {
		return ErrFileIsNil
	}
	if lfc.Length == 0 {
		lfc.BlocksList = nil
		return nil
	}
	count := 1 + (lfc.Length-1)/chunkSize
	if int64(int(count)) != count {
		return os.ErrInvalid
	}
	blocks := make([]string, int(count))
	workers := min(runtime.GOMAXPROCS(0), 16, len(blocks))
	var wg sync.WaitGroup
	var firstErr error
	var once sync.Once
	done := make(chan struct{})
	wg.Add(workers)
	for worker := range workers {
		go func() {
			defer wg.Done()
			buf := make([]byte, min(chunkSize, lfc.Length, 128<<10))
			h := md5.New()
			for i := worker; i < len(blocks); i += workers {
				start := int64(i) * chunkSize
				end := start + min(chunkSize, lfc.Length-start)
				h.Reset()
				for pos := start; pos < end; {
					select {
					case <-done:
						return
					default:
					}
					data := buf[:min(int64(len(buf)), end-pos)]
					if _, err := lfc.file.ReadAt(data, pos); err != nil {
						once.Do(func() { firstErr = err; close(done) })
						return
					}
					h.Write(data)
					pos += int64(len(data))
				}
				var digest [md5.Size]byte
				blocks[i] = hex.EncodeToString(h.Sum(digest[:0]))
			}
		}()
	}
	wg.Wait()
	if firstErr != nil {
		return firstErr
	}
	lfc.BlocksList = blocks
	return nil
}

package pcsdownload

import (
	"fmt"
	"github.com/qjfoidnh/BaiduPCS-Go/baidupcs"
	"github.com/qjfoidnh/BaiduPCS-Go/requester"
	"github.com/qjfoidnh/BaiduPCS-Go/requester/downloader"
	"github.com/qjfoidnh/BaiduPCS-Go/requester/transfer"
	"net/http"
	"os"
	"strconv"
)

// IsSkipMd5Checksum 是否忽略某些校验
func IsSkipMd5Checksum(size int64, md5Str string) bool {
	switch {
	case size == 1749504 && md5Str == "48bb9b0361dc9c672f3dc7b3ffcfde97": //8秒温馨提示
		fallthrough
	case size == 120 && md5Str == "6c1b84914588d09a6e5ec43605557457": //温馨提示文字版
		return true
	}
	return false
}

// BaiduPCSURLCheckFunc downloader 首次检查下载地址要执行的函数
func BaiduPCSURLCheckFunc(client *requester.HTTPClient, durl string) (contentLength int64, resp *http.Response, err error) {
	return requestRange(client, durl, baidupcs.InitRangeSize)
}

// Large parallel locate downloads also start with a 4 MiB block.
// Keep short probes for resumes, throttled streams and small parallel files.
func (dtu *DownloadTaskUnit) downloadPlan() (*downloader.Config, downloader.DURLCheckFunc) {
	cfg := dtu.Cfg.Copy()
	if dtu.DownloadMode != DownloadModeLocate || cfg.MaxParallel < 1 || cfg.MaxRate != 0 ||
		cfg.Mode != transfer.RangeGenMode_BlockSize || dtu.FileInfo == nil || dtu.FileInfo.Size <= baidupcs.InitRangeSize ||
		(cfg.MaxParallel > 1 && dtu.FileInfo.Size <= 64<<20) {
		return cfg, BaiduPCSURLCheckFunc
	}
	if !cfg.IsTest && cfg.InstanceStatePath != "" {
		info, err := os.Stat(cfg.InstanceStatePath)
		if (err == nil && info.Size() > 0) || (err != nil && !os.IsNotExist(err)) {
			return cfg, BaiduPCSURLCheckFunc
		}
	}
	// Keep route changes responsive for large downloads.
	span := min(dtu.FileInfo.Size, int64(16<<20))
	if dtu.FileInfo.Size > 64<<20 {
		span = 4 << 20
	}
	return cfg, func(client *requester.HTTPClient, link string) (int64, *http.Response, error) {
		size, resp, err := requestRange(client, link, span)
		if err != nil {
			return size, resp, err
		}
		switch resp.StatusCode {
		case http.StatusBadRequest, http.StatusRequestedRangeNotSatisfiable:
			resp.Body.Close()
			return BaiduPCSURLCheckFunc(client, link)
		case http.StatusPartialContent, http.StatusOK:
			if resp.ContentLength >= span && size == dtu.FileInfo.Size {
				cfg.BlockSize = span
				if size > 64<<20 && resp.StatusCode == http.StatusPartialContent && resp.ContentLength == span {
					cfg.MaxRangeSize = 16 << 20
					if cfg.MaxParallel > 1 {
						cfg.MaxRangeSize = 8 << 20
					}
				}
			}
		}
		return size, resp, nil
	}
}

func requestRange(client *requester.HTTPClient, durl string, span int64) (contentLength int64, resp *http.Response, err error) {
	resp, err = client.Req(http.MethodGet, durl, nil, map[string]string{
		"Range": "bytes=0-" + strconv.FormatInt(span-1, 10),
	})
	if err != nil {
		if resp != nil {
			resp.Body.Close()
		}
		return 0, nil, err
	}

	contentLengthStr := resp.Header.Get("x-bs-file-size")
	contentLength, err = strconv.ParseInt(contentLengthStr, 10, 64)
	if err != nil || contentLength <= 0 {
		if resp.StatusCode == http.StatusPartialContent {
			contentLength = downloader.ParseContentRange(resp.Header.Get("Content-Range"))
			if contentLength <= 0 {
				resp.Body.Close()
				return 0, nil, fmt.Errorf("partial response lacks total file size")
			}
		} else {
			contentLength = resp.ContentLength
		}
	}
	return contentLength, resp, nil
}

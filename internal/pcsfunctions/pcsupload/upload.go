package pcsupload

import (
	"context"
	"github.com/qjfoidnh/BaiduPCS-Go/baidupcs"
	"github.com/qjfoidnh/BaiduPCS-Go/baidupcs/pcserror"
	"github.com/qjfoidnh/BaiduPCS-Go/internal/pcsconfig"
	"github.com/qjfoidnh/BaiduPCS-Go/requester"
	"github.com/qjfoidnh/BaiduPCS-Go/requester/multipartreader"
	"github.com/qjfoidnh/BaiduPCS-Go/requester/rio"
	"github.com/qjfoidnh/BaiduPCS-Go/requester/uploader"
	"io"
	"net/http"
	"net/url"
	"slices"
	"sync"
	"time"
)

type (
	PCSUpload struct {
		routeMu      sync.Mutex
		remaining    []string
		origin       string
		lastRotation int
		clientOnce   sync.Once
		client       *requester.HTTPClient
		pcs          *baidupcs.BaiduPCS
		targetPath   string
	}

	EmptyReaderLen64 struct {
	}
)

func (pu *PCSUpload) uploadClient(jar http.CookieJar) *requester.HTTPClient {
	pu.clientOnce.Do(func() {
		pu.client = pcsconfig.Config.PCSHTTPClient()
		pu.client.SetCookiejar(jar)
		pu.client.SetTimeout(200 * time.Second)
		// Dynamic upload hosts share the account jar. Verify the TLS peer.
		if transport, ok := pu.client.Transport.(*http.Transport); ok {
			transport.TLSClientConfig = nil
		}
	})
	return pu.client
}

const pcsPeriod = 256 // 上传多少个分片更换一次pcsHost

func (e EmptyReaderLen64) Read(p []byte) (n int, err error) {
	return 0, io.EOF
}

func (e EmptyReaderLen64) Len() int64 {
	return 0
}

func NewPCSUpload(pcs *baidupcs.BaiduPCS, targetPath string) uploader.MultiUpload {
	return &PCSUpload{
		pcs:        pcs,
		targetPath: targetPath,
	}
}

func (pu *PCSUpload) lazyInit() {
	if pu.pcs == nil {
		pu.pcs = &baidupcs.BaiduPCS{}
	}
}

// Precreate preserves the server's priority order. All workers share the
// chosen connection pool, and the configured address is the last fallback.
func (pu *PCSUpload) Precreate() (string, pcserror.Error) {
	pu.lazyInit()
	pu.pcs.GetClient()
	origin := pu.pcs.URL().Host
	_, hosts := pu.pcs.UploadHosts()
	if len(hosts) > 0 {
		pu.pcs.SetPCSAddr(hosts[0])
		pu.remaining = append([]string(nil), hosts[1:]...)
		if !slices.Contains(hosts, origin) {
			pu.origin = origin
		}
	}
	return origin, nil
}

// A late failure from another worker must not skip the new host. Only
// subsequent attempts change routes, never in-flight request bodies.
func (pu *PCSUpload) advanceRoute(host string) {
	pu.routeMu.Lock()
	defer pu.routeMu.Unlock()
	if host != pu.pcs.GetPCSAddr() {
		return
	}
	if len(pu.remaining) > 0 {
		pu.pcs.SetPCSAddr(pu.remaining[0])
		pu.remaining = pu.remaining[1:]
	} else if pu.origin != "" {
		pu.pcs.SetPCSAddr(pu.origin)
		pu.origin = ""
	}
}

// Rotate healthy hosts periodically, keeping the original address in
// reserve for failures. Retrying one part must not trigger a second rotation.
func (pu *PCSUpload) rotateRoute(part int) {
	// Part indexes start at zero. Finish the current group on its warm connection.
	if part == 0 || part%pcsPeriod != 0 {
		return
	}
	pu.routeMu.Lock()
	defer pu.routeMu.Unlock()
	if len(pu.remaining) == 0 || part <= pu.lastRotation {
		return
	}
	pu.lastRotation = part
	old := pu.pcs.GetPCSAddr()
	pu.pcs.SetPCSAddr(pu.remaining[0])
	pu.remaining = append(pu.remaining[1:], old)
}

func (pu *PCSUpload) TmpFile(ctx context.Context, uploadId, targetPath string, partSeq int, partOffset int64, r rio.ReaderLen64) (checksum string, uperr error) {
	pu.lazyInit()

	var respErr *uploader.MultiError

	// 每上传一定量分片切换一次动态pcs addr
	pu.rotateRoute(partSeq)

	checksum, pcsError := pu.pcs.UploadTmpFile(uploadId, targetPath, partSeq, partOffset, func(uploadURL string, jar http.CookieJar) (resp *http.Response, err error) {

		mr := multipartreader.NewMultipartReader()
		mr.AddFormFile("uploadedfile", "", r)
		mr.CloseMultipart()

		resp, err = pu.uploadClient(jar).ReqContext(ctx, http.MethodPost, uploadURL, mr, nil)
		if ctx.Err() == nil && (err != nil || (resp != nil && resp.StatusCode >= 500)) {
			if u, parseErr := url.Parse(uploadURL); parseErr == nil {
				pu.advanceRoute(u.Host)
			}
		}
		if resp != nil {
			switch resp.StatusCode {
			case 400, 401, 403, 413:
				respErr = &uploader.MultiError{Terminated: true}
			}
		}
		return
	})

	if respErr != nil && pcsError != nil {
		respErr.Err = pcsError
		return checksum, respErr
	}

	return checksum, pcsError
}

func (pu *PCSUpload) CreateSuperFile(pcsHost, policy, uploadId string, fileSize int64, checksumMap map[int]string) (err error) {
	pu.lazyInit()
	pu.pcs.SetPCSAddr(pcsHost) // 恢复默认pcs服务器
	return pu.pcs.UploadCreateSuperFile(uploadId, policy, fileSize, pu.targetPath, checksumMap)
}

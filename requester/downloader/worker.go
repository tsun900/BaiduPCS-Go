package downloader

import (
	"context"
	"errors"
	"fmt"
	"github.com/qjfoidnh/BaiduPCS-Go/requester"
	"github.com/qjfoidnh/BaiduPCS-Go/requester/rio/speeds"
	"github.com/qjfoidnh/BaiduPCS-Go/requester/transfer"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

type (
	//Worker 工作单元
	Worker struct {
		totalSize    int64 // 整个文件的大小, worker请求range时会获取尝试获取该值, 如果不匹配, 则返回错误
		wrange       *transfer.Range
		speedsStat   *speeds.Speeds
		id           int    //id
		url          string //下载地址
		referer      string //来源地址
		acceptRanges string
		client       *requester.HTTPClient
		firstResp    *http.Response // 第一个响应
		writerAt     io.WriterAt
		writeMu      *sync.Mutex
		execMu       sync.Mutex

		control        sync.Mutex
		parent         context.Context
		cancel         context.CancelFunc
		resume         chan struct{}
		buf            []byte
		sizing         *rangeSizing
		changed        chan<- struct{}
		err            error
		status         WorkerStatus
		downloadStatus *transfer.DownloadStatus //总的下载状态
	}

	// WorkerList worker列表
	WorkerList []*Worker
)

// Duplicate 构造新的列表
func (wl WorkerList) Duplicate() WorkerList {
	n := make(WorkerList, len(wl))
	copy(n, wl)
	return n
}

// NewWorker 初始化Worker
func NewWorker(id int, durl string, writerAt io.WriterAt) *Worker {
	return &Worker{
		id:       id,
		url:      durl,
		writerAt: writerAt,
	}
}

// ID 返回worker ID
func (wer *Worker) ID() int {
	return wer.id
}

func (wer *Worker) lazyInit() {
	if wer.client == nil {
		wer.client = requester.NewHTTPClient()
	}
	if wer.wrange == nil {
		wer.wrange = &transfer.Range{}
	}
	if wer.acceptRanges == "" && wer.wrange.LoadBegin() == 0 && wer.wrange.LoadEnd() == 0 {
		// 取消多线程下载
		wer.wrange.StoreEnd(-2)
	}
	if wer.speedsStat == nil {
		wer.speedsStat = &speeds.Speeds{}
	}
}

// SetTotalSize 设置整个文件的大小, worker请求range时会获取尝试获取该值, 如果不匹配, 则返回错误
func (wer *Worker) SetTotalSize(size int64) {
	wer.totalSize = size
}

// SetClient 设置http客户端
func (wer *Worker) SetClient(c *requester.HTTPClient) {
	wer.client = c
}

// SetAcceptRange 设置AcceptRange
func (wer *Worker) SetAcceptRange(acceptRanges string) {
	wer.acceptRanges = acceptRanges
}

// SetRange 设置请求范围
func (wer *Worker) SetRange(r *transfer.Range) {
	if wer.wrange == nil {
		wer.wrange = r
		return
	}
	wer.wrange.StoreBegin(r.LoadBegin())
	wer.wrange.StoreEnd(r.LoadEnd())
}

// SetReferer 设置来源
func (wer *Worker) SetReferer(referer string) {
	wer.referer = referer
}

// SetWriteMutex 设置数据写锁
func (wer *Worker) SetWriteMutex(mu *sync.Mutex) {
	wer.writeMu = mu
}

// SetDownloadStatus 增加其他需要统计的数据
func (wer *Worker) SetDownloadStatus(downloadStatus *transfer.DownloadStatus) {
	wer.downloadStatus = downloadStatus
}

// GetStatus 返回下载状态
func (wer *Worker) GetStatus() WorkerStatuser {
	// 空接口与空指针不等价
	return &wer.status
}

// GetRange 返回worker范围
func (wer *Worker) GetRange() *transfer.Range {
	return wer.wrange
}

// GetSpeedsPerSecond 获取每秒的速度
func (wer *Worker) GetSpeedsPerSecond() int64 {
	return wer.speedsStat.GetSpeeds()
}

// Pause parks the read loop without blocking the caller or racing a finished worker.
func (wer *Worker) Pause() {
	wer.control.Lock()
	defer wer.control.Unlock()
	if wer.acceptRanges != "" && wer.resume == nil && !wer.Completed() {
		wer.resume = make(chan struct{})
	}
}

func (wer *Worker) Resume() {
	wer.control.Lock()
	defer wer.control.Unlock()
	if wer.resume != nil {
		close(wer.resume)
		wer.resume = nil
	}
}

func (wer *Worker) Cancel() error {
	wer.control.Lock()
	defer wer.control.Unlock()
	if wer.cancel != nil {
		wer.cancel()
	}
	return nil
}

func (wer *Worker) Reset() {
	wer.Cancel()
	wer.ClearStatus()
	go wer.Execute()
}

// Canceled 是否已经取消
func (wer *Worker) Canceled() bool {
	return wer.status.StatusCode() == StatusCodeCanceled
}

// Completed 是否已经完成
func (wer *Worker) Completed() bool {
	switch wer.status.StatusCode() {
	case StatusCodeSucceeded, StatusCodeCanceled:
		return true
	default:
		return false
	}
}

// Failed 是否失败
func (wer *Worker) Failed() bool {
	switch wer.status.StatusCode() {
	case StatusCodeFailed, StatusCodeInternalError, StatusCodeTooManyConnections, StatusCodeNetError:
		return true
	default:
		return false
	}
}

// ClearStatus 清空状态
func (wer *Worker) ClearStatus() {
	wer.status.SetStatusCode(StatusCodeInit)
}

// Err 返回worker错误
func (wer *Worker) Err() error {
	wer.control.Lock()
	defer wer.control.Unlock()
	return wer.err
}

// Execute serializes retries and publishes a result only after the body is closed.
func (wer *Worker) Execute() {
	wer.execMu.Lock()
	defer wer.execMu.Unlock()
	wer.lazyInit()
	parent := wer.parent
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	wer.control.Lock()
	wer.cancel = cancel
	wer.control.Unlock()
	started := time.Now()
	code, err := wer.runRange(ctx)
	if wer.sizing != nil {
		wer.sizing.observe(time.Since(started), code == StatusCodeSucceeded)
	}
	cancel()
	wer.control.Lock()
	wer.cancel = nil
	wer.err = err
	wer.status.SetStatusCode(code)
	wer.control.Unlock()
	select {
	case wer.changed <- struct{}{}:
	default:
	}
}

// A short probe, an interrupted request or a server-side range cap may
// leave part of the reserved interval outstanding. Continue from the
// committed offset; the monitor must never see a partial success.
func (wer *Worker) runRange(ctx context.Context) (StatusCode, error) {
	for {
		begin, end := wer.wrange.LoadBegin(), wer.wrange.LoadEnd()
		probe := wer.firstResp
		if wer.sizing != nil {
			end = begin + min(end-begin, wer.sizing.next)
		}
		code, err := wer.transfer(ctx, end)
		if ctx.Err() != nil {
			return StatusCodeCanceled, ctx.Err()
		}
		if errors.Is(err, errRangeTooLarge) {
			wer.sizing.limit = wer.sizing.base
			wer.sizing.next = wer.sizing.base
			continue
		}
		if code == StatusCodeSucceeded && wer.sizing != nil && wer.wrange.Len() > 0 {
			continue // finished one sub-request of a larger reservation
		}
		if probe != nil && probe.StatusCode == http.StatusPartialContent && code == StatusCodeFailed &&
			errors.Is(err, io.ErrUnexpectedEOF) && wer.wrange.LoadBegin() > begin {
			continue
		}
		return code, err
	}
}

func (wer *Worker) transfer(ctx context.Context, end int64) (StatusCode, error) {
	single := wer.acceptRanges == ""
	first := wer.firstResp
	wer.firstResp = nil
	if first != nil {
		closeBody := sync.OnceFunc(func() { first.Body.Close() })
		stop := context.AfterFunc(ctx, closeBody)
		defer func() { stop(); closeBody() }()
	}
	if !single && wer.wrange.Len() <= 0 {
		return StatusCodeSucceeded, nil
	}
	wer.status.SetStatusCode(StatusCodePending)
	resp := first
	if resp == nil {
		header := map[string]string{}
		if wer.referer != "" {
			header["Referer"] = wer.referer
		}
		if !single {
			header["Range"] = fmt.Sprintf("%s=%d-%d", wer.acceptRanges, wer.wrange.LoadBegin(), end-1)
		}
		var err error
		resp, err = wer.client.ReqContext(ctx, http.MethodGet, wer.url, nil, header)
		if err != nil {
			if ctx.Err() != nil {
				return StatusCodeCanceled, ctx.Err()
			}
			return StatusCodeNetError, err
		}
		defer resp.Body.Close()
		if wer.sizing != nil && wer.sizing.rejected(resp, end-wer.wrange.LoadBegin()) {
			return StatusCodeFailed, errRangeTooLarge
		}
	}
	switch resp.StatusCode {
	case http.StatusOK, http.StatusPartialContent:
	case 416, 403, 404:
		return StatusCodeInternalError, errors.New(resp.Status)
	case 429, 509:
		return StatusCodeTooManyConnections, errors.New(resp.Status)
	default:
		return StatusCodeNetError, errors.New(resp.Status)
	}
	if !single {
		if resp.StatusCode == http.StatusOK && wer.wrange.LoadBegin() != 0 {
			return StatusCodeInternalError, errors.New("server ignored the requested byte range")
		}
		if raw := resp.Header.Get("Content-Range"); raw != "" {
			part, _, _ := strings.Cut(strings.TrimPrefix(raw, "bytes "), "-")
			start, err := strconv.ParseInt(part, 10, 64)
			if err != nil || start != wer.wrange.LoadBegin() {
				return StatusCodeInternalError, fmt.Errorf("unexpected Content-Range: %q", raw)
			}
		}
		expected := end - wer.wrange.LoadBegin()
		if first == nil && resp.ContentLength >= 0 && resp.ContentLength != expected {
			return StatusCodeInternalError, fmt.Errorf("Content-Length is unexpected: %d, need %d", resp.ContentLength, expected)
		}
		if total := ParseContentRange(resp.Header.Get("Content-Range")); total > 0 && wer.totalSize > 0 && total != wer.totalSize {
			return StatusCodeInternalError, fmt.Errorf("Content-Range total length is unexpected: %d, need %d", total, wer.totalSize)
		}
	}
	if len(wer.buf) == 0 {
		wer.buf = make([]byte, CacheSize)
	}
	for {
		wer.control.Lock()
		resume := wer.resume
		wer.control.Unlock()
		if resume != nil {
			wer.status.SetStatusCode(StatusCodePaused)
			select {
			case <-ctx.Done():
				return StatusCodeCanceled, ctx.Err()
			case <-resume:
			}
		}
		if ctx.Err() != nil {
			return StatusCodeCanceled, ctx.Err()
		}
		wer.status.SetStatusCode(StatusCodeDownloading)
		buf := wer.buf
		if !single {
			left := min(wer.wrange.LoadEnd(), end) - wer.wrange.LoadBegin()
			if left <= 0 {
				return StatusCodeSucceeded, nil
			}
			buf = buf[:min(int64(len(buf)), left)]
		}
		n, err := resp.Body.Read(buf)
		if ctx.Err() != nil {
			return StatusCodeCanceled, ctx.Err()
		}
		if n > 0 {
			if wer.downloadStatus != nil {
				wer.downloadStatus.AddSpeedsDownloaded(int64(n))
			}
			wer.speedsStat.Add(int64(n))
			if writeErr := wer.commit(buf[:n], single); writeErr != nil {
				return StatusCodeInternalError, writeErr
			}
		}
		if !single && (wer.wrange.Len() <= 0 || wer.wrange.LoadBegin() == end) {
			return StatusCodeSucceeded, nil
		}
		if err != nil {
			if single && err == io.EOF {
				return StatusCodeSucceeded, nil
			}
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			if single {
				return StatusCodeInternalError, err
			}
			return StatusCodeFailed, err
		}
	}
}

// commit serializes writes with range splits so a reassigned tail cannot be overwritten.
func (wer *Worker) commit(data []byte, single bool) error {
	wer.status.SetStatusCode(StatusCodeWaitToWrite)
	if wer.writeMu != nil {
		wer.writeMu.Lock()
		defer wer.writeMu.Unlock()
	}
	if !single {
		data = data[:min(int64(len(data)), max(0, wer.wrange.Len()))]
	}
	if len(data) == 0 {
		return nil
	}
	if wer.writerAt != nil {
		n, err := wer.writerAt.WriteAt(data, wer.wrange.LoadBegin())
		if err != nil {
			return err
		}
		if n != len(data) {
			return io.ErrShortWrite
		}
	}
	n := int64(len(data))
	wer.wrange.AddBegin(n)
	if wer.downloadStatus != nil {
		wer.downloadStatus.AddDownloaded(n)
		if single {
			wer.downloadStatus.AddTotalSize(n)
		}
	}
	return nil
}

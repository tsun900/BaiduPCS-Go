package uploader

import (
	"context"
	"errors"
	"github.com/oleiade/lane"
	"github.com/qjfoidnh/BaiduPCS-Go/pcsutil/waitgroup"
	"os"
	"sync"
)

type (
	worker struct {
		id         int
		partOffset int64
		splitUnit  SplitUnit
		checksum   string
	}

	workerList []*worker
)

func (werl *workerList) Readed() int64 {
	var readed int64
	for _, wer := range *werl {
		readed += wer.splitUnit.Readed()
	}
	return readed
}

func (muer *MultiUploader) upload() (uperr error) {
	originPCSHost, err := muer.multiUpload.Precreate()
	if err != nil {
		return err
	}
	uploadDeque := lane.NewDeque()

	var (
		checksumMap = make(map[int]string, len(muer.workers)) // key: wer.id, value: checksum
		mu          sync.Mutex
	)

	// 加入队列
	for _, wer := range muer.workers {
		if wer.checksum == "" {
			uploadDeque.Append(wer)
		} else {
			checksumMap[wer.id] = wer.checksum
		}
	}

	select {
	case <-muer.canceled:
		return context.Canceled
	default:
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		select {
		case <-muer.canceled:
			cancel()
		case <-ctx.Done():
		}
	}()
	for uploadDeque.Size() > 0 && !muer.isStopped() && ctx.Err() == nil {
		wg := waitgroup.NewWaitGroup(muer.config.Parallel)
		for uploadDeque.Size() > 0 && !muer.isStopped() && ctx.Err() == nil {
			wg.AddDelta()
			if muer.isStopped() || ctx.Err() != nil {
				wg.Done()
				break
			}
			wer := uploadDeque.Shift().(*worker)
			go func() {
				defer wg.Done()
				checksum, err := muer.multiUpload.TmpFile(ctx, muer.instanceState.Uploadid, muer.targetPath, wer.id, wer.partOffset, wer.splitUnit)
				// Bound buffer retention by the active parallelism, not the number of blocks.
				if b, ok := wer.splitUnit.(*bufioFileBlock); ok {
					b.bufio = nil
				}
				if err != nil {
					var me *MultiError
					if errors.As(err, &me) && me.Terminated {
						mu.Lock()
						if uperr == nil {
							uperr = me.Err
						}
						mu.Unlock()
						muer.Cancel()
						cancel()
						return
					}
					if ctx.Err() != nil || muer.isStopped() {
						return
					}
					uploaderVerbose.Warnf("upload err: %s, id: %d\n", err, wer.id)
					wer.splitUnit.Seek(0, os.SEEK_SET)
					uploadDeque.Append(wer)
					return
				}
				muer.stateMu.Lock()
				wer.checksum = checksum
				checksumMap[wer.id] = checksum
				muer.stateMu.Unlock()
				select {
				case muer.updateInstanceStateChan <- struct{}{}:
				default:
				}
			}()
		}
		wg.Wait()
	}

	select {
	case <-muer.canceled:
		if uperr != nil {
			return uperr
		}
		return context.Canceled
	default:
	}

	if muer.isStopped() { // 优雅停止: 文件未完整上传, 不合并 superfile, 交由断点续传处理
		return context.Canceled
	}

	cerr := muer.multiUpload.CreateSuperFile(originPCSHost, muer.config.Policy, muer.instanceState.Uploadid, muer.file.Len(), checksumMap)
	if cerr != nil {
		return cerr
	}

	return
}

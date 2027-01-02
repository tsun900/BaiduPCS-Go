package downloader

import (
	"context"
	"errors"
	"github.com/qjfoidnh/BaiduPCS-Go/pcsverbose"
	"github.com/qjfoidnh/BaiduPCS-Go/requester/transfer"
	"sort"
	"sync"
	"time"
)

var (
	//ErrNoWokers no workers
	ErrNoWokers = errors.New("no workers")
)

type (
	//Monitor 线程监控器
	Monitor struct {
		workers         WorkerList
		changed         chan struct{}
		running         sync.WaitGroup
		status          *transfer.DownloadStatus
		instanceState   *InstanceState
		completed       chan struct{}
		err             error
		resetController *ResetController
		isReloadWorker  bool //是否重载worker, 单线程模式不重载

		// 临时变量
		lastAvaliableIndex int
	}

	// RangeWorkerFunc 遍历workers的函数
	RangeWorkerFunc func(key int, worker *Worker) bool
)

// NewMonitor 初始化Monitor
func NewMonitor() *Monitor {
	monitor := &Monitor{completed: make(chan struct{}), changed: make(chan struct{}, 1)}
	return monitor
}

func (mt *Monitor) lazyInit() {
	if mt.workers == nil {
		mt.workers = make(WorkerList, 0, 100)
	}
	if mt.status == nil {
		mt.status = transfer.NewDownloadStatus()
	}
	if mt.resetController == nil {
		mt.resetController = NewResetController(80)
	}
}

// InitMonitorCapacity 初始化workers, 用于Append
func (mt *Monitor) InitMonitorCapacity(capacity int) {
	mt.workers = make(WorkerList, 0, capacity)
}

// Append 增加Worker
func (mt *Monitor) Append(worker *Worker) {
	if worker == nil {
		return
	}
	mt.workers = append(mt.workers, worker)
}

// SetWorkers 设置workers, 此操作会覆盖原有的workers
func (mt *Monitor) SetWorkers(workers WorkerList) {
	mt.workers = workers
}

// SetStatus 设置DownloadStatus
func (mt *Monitor) SetStatus(status *transfer.DownloadStatus) {
	mt.status = status
}

// SetInstanceState 设置状态
func (mt *Monitor) SetInstanceState(instanceState *InstanceState) {
	mt.instanceState = instanceState
}

// Status 返回DownloadStatus
func (mt *Monitor) Status() *transfer.DownloadStatus {
	return mt.status
}

// Err 返回遇到的错误
func (mt *Monitor) Err() error {
	return mt.err
}

// CompletedChan 获取completed chan
func (mt *Monitor) CompletedChan() <-chan struct{} {
	return mt.completed
}

// GetAvailableWorker 获取空闲的worker
func (mt *Monitor) GetAvailableWorker() *Worker {
	workerCount := len(mt.workers)
	for i := mt.lastAvaliableIndex; i < mt.lastAvaliableIndex+workerCount; i++ {
		index := i % workerCount
		worker := mt.workers[index]
		if worker.status.StatusCode() == StatusCodeSucceeded {
			mt.lastAvaliableIndex = index
			return worker
		}
	}
	return nil
}

// GetAllWorkersRange 获取所有worker的范围
func (mt *Monitor) GetAllWorkersRange() transfer.RangeList {
	allWorkerRanges := make(transfer.RangeList, 0, len(mt.workers))
	for _, worker := range mt.workers {
		allWorkerRanges = append(allWorkerRanges, worker.GetRange())
	}
	return allWorkerRanges
}

// NumLeftWorkers 剩余的worker数量
func (mt *Monitor) NumLeftWorkers() (num int) {
	for _, worker := range mt.workers {
		if !worker.Completed() {
			num++
		}
	}
	return
}

// SetReloadWorker 是否重载worker
func (mt *Monitor) SetReloadWorker(b bool) {
	mt.isReloadWorker = b
}

// IsLeftWorkersAllFailed 剩下的线程是否全部失败
func (mt *Monitor) IsLeftWorkersAllFailed() bool {
	failedNum := 0
	for _, worker := range mt.workers {
		if worker.Completed() {
			continue
		}

		if worker.Failed() {
			failedNum++
		} else {
			return false
		}
	}
	return failedNum != 0
}

// Only the monitor starts attempts. Coalesced notifications wake it immediately.
func (mt *Monitor) start(w *Worker) {
	w.ClearStatus()
	mt.running.Add(1)
	go func() { defer mt.running.Done(); w.Execute() }()
}

func (mt *Monitor) finished() bool {
	all := true
	for _, w := range mt.workers {
		switch w.status.StatusCode() {
		case StatusCodeInternalError:
			mt.err = w.Err()
			return true
		case StatusCodeSucceeded:
		default:
			all = false
		}
	}
	gen := mt.status.RangeListGen()
	return all && (gen == nil || gen.IsDone())
}

func (mt *Monitor) saveProgress() {
	if mt.instanceState != nil {
		mt.instanceState.Put(&transfer.DownloadInstanceInfo{DownloadStatus: mt.status, Ranges: mt.GetAllWorkersRange()})
	}
}

// ResetFailedAndNetErrorWorkers 重设部分网络错误的worker
func (mt *Monitor) ResetFailedAndNetErrorWorkers() {
	for k := range mt.workers {
		if !mt.resetController.CanReset() {
			continue
		}

		switch mt.workers[k].GetStatus().StatusCode() {
		case StatusCodeNetError, StatusCodeTooManyConnections:
			pcsverbose.Verbosef("DEBUG: monitor: ResetFailedAndNetErrorWorkers: reset StatusCodeNetError worker, id: %d\n", mt.workers[k].id)
			goto reset
		case StatusCodeFailed:
			pcsverbose.Verbosef("DEBUG: monitor: ResetFailedAndNetErrorWorkers: reset StatusCodeFailed worker, id: %d\n", mt.workers[k].id)
			goto reset
		default:
			continue
		}

	reset:
		mt.start(mt.workers[k])
		mt.resetController.AddResetNum()
	}
}

// RangeWorker 遍历worker
func (mt *Monitor) RangeWorker(f RangeWorkerFunc) {
	for k := range mt.workers {
		if !f(k, mt.workers[k]) {
			break
		}
	}
}

// Pause 暂停所有的下载
func (mt *Monitor) Pause() {
	for k := range mt.workers {
		mt.workers[k].Pause()
	}
}

// Resume 恢复所有的下载
func (mt *Monitor) Resume() {
	for k := range mt.workers {
		mt.workers[k].Resume()
	}
}

// TryAddNewWork 尝试加入新range
func (mt *Monitor) TryAddNewWork() {
	if mt.status == nil {
		return
	}
	gen := mt.status.RangeListGen()
	if gen == nil {
		return
	}
	// Several workers can finish before the single wakeup is handled.
	// Refill all idle slots, while retaining the per-window request budget.
	for range mt.workers {
		if gen.IsDone() || !mt.resetController.CanReset() {
			return
		}
		w := mt.GetAvailableWorker()
		if w == nil {
			return
		}
		var span int64
		if w.sizing != nil {
			span = w.sizing.next
			// Leave enough small blocks for the last two waves of workers.
			if len(mt.workers) > 1 && (mt.status.TotalSize()-gen.LoadBegin())/int64(len(mt.workers))/2 < span {
				span = 0
			}
		}
		_, r := gen.GenRangeSize(span)
		if r == nil {
			return
		}
		w.SetRange(r)
		mt.resetController.AddResetNum()
		pcsverbose.Verbosef("MONITOR: worker[%d] add new range: %s\n", w.ID(), r.ShowDetails())
		mt.start(w)
	}
}

// DynamicSplitWorker 动态分配线程
func (mt *Monitor) DynamicSplitWorker(worker *Worker) {
	if !mt.resetController.CanReset() {
		return
	}

	switch worker.status.StatusCode() {
	case StatusCodeDownloading, StatusCodeFailed, StatusCodeNetError:
	//pass
	default:
		return
	}

	// 筛选空闲的Worker
	availableWorker := mt.GetAvailableWorker()
	if availableWorker == nil || worker == availableWorker { // 没有空的
		return
	}

	if worker.writeMu != nil {
		worker.writeMu.Lock()
		defer worker.writeMu.Unlock()
	}
	workerRange := worker.GetRange()

	end := workerRange.LoadEnd()
	middle := (workerRange.LoadBegin() + end) / 2

	if end-middle < MinParallelSize/5 { // 如果线程剩余的下载量太少, 不分配空闲线程
		return
	}

	// 折半
	availableWorkerRange := availableWorker.GetRange()
	availableWorkerRange.StoreBegin(middle) // middle不能加1
	availableWorkerRange.StoreEnd(end)
	availableWorker.ClearStatus()

	workerRange.StoreEnd(middle)

	mt.resetController.AddResetNum()
	pcsverbose.Verbosef("MONITOR: worker duplicated: %d <- %d\n", availableWorker.ID(), worker.ID())
	mt.start(availableWorker)
}

// ResetWorker 重设长时间无响应, 和下载速度为 0 的 Worker
func (mt *Monitor) ResetWorker(worker *Worker) {
	if !mt.resetController.CanReset() { //达到最大重载次数
		return
	}

	if worker.Completed() {
		return
	}

	// 忽略正在写入数据到硬盘的
	// 过滤速度有变化的线程
	status := worker.GetStatus()
	speeds := worker.GetSpeedsPerSecond()
	if speeds != 0 {
		return
	}

	switch status.StatusCode() {
	case StatusCodeInit, StatusCodePending, StatusCodeReseted:
		fallthrough
	case StatusCodeWaitToWrite: // 正在写入数据
		fallthrough
	case StatusCodePaused: // 已暂停
		// 忽略, 返回
		return
	}

	mt.resetController.AddResetNum()

	// 重设连接
	pcsverbose.Verbosef("MONITOR: worker[%d] reload\n", worker.ID())
	worker.Cancel()
	mt.start(worker)
}

// Execute 执行任务
func (mt *Monitor) Execute(cancelCtx context.Context) {
	if mt.completed == nil {
		mt.completed = make(chan struct{})
	}
	if mt.changed == nil {
		mt.changed = make(chan struct{}, 1)
	}
	ctx, cancel := context.WithCancel(cancelCtx)
	defer func() {
		cancel()
		mt.running.Wait()
		if mt.err != nil && mt.status != nil && len(mt.workers) > 0 {
			mt.saveProgress()
		}
		close(mt.completed)
	}()
	if len(mt.workers) == 0 {
		mt.err = ErrNoWokers
		return
	}

	mt.lazyInit()
	for _, worker := range mt.workers {
		worker.SetDownloadStatus(mt.status)
		worker.parent = ctx
		worker.changed = mt.changed
		worker.lazyInit()
		mt.start(worker)
	}

	ticker := time.NewTicker(990 * time.Millisecond)
	ticker2 := time.NewTicker(99 * time.Millisecond)
	defer ticker.Stop()
	defer ticker2.Stop()

	//开始监控
	for {
		select {
		case <-cancelCtx.Done():
			mt.err = cancelCtx.Err()
			return
		case <-mt.changed:
			if cancelCtx.Err() != nil {
				mt.err = cancelCtx.Err()
				return
			}
			if mt.finished() {
				return
			}
			mt.TryAddNewWork()
		case <-ticker.C:
			// 初始化监控工作
			mt.ResetFailedAndNetErrorWorkers()

			mt.status.UpdateSpeeds() // 更新速度

			mt.saveProgress()

			// 不重载worker
			if !mt.isReloadWorker {
				continue
			}

			// 更新maxSpeeds
			mt.status.SetMaxSpeeds(mt.status.SpeedsPerSecond())

			// 速度减慢或者全部失败, 开始监控
			// 只有一个worker时不重设连接
			isLeftWorkersAllFailed := mt.IsLeftWorkersAllFailed()
			if mt.status.SpeedsPerSecond() < mt.status.MaxSpeeds()/6 || isLeftWorkersAllFailed {
				if isLeftWorkersAllFailed {
					pcsverbose.Verbosef("DEBUG: monitor: All workers failed\n")
				}
				mt.status.ClearMaxSpeeds() //清空最大速度的统计

				// 先进行动态分配线程
				pcsverbose.Verbosef("DEBUG: monitor: start duplicate.\n")
				ordered := mt.workers.Duplicate()
				sort.Sort(ByLeftDesc{ordered})
				for _, worker := range ordered {
					//动态分配线程
					mt.DynamicSplitWorker(worker)
				}

				// 重设长时间无响应, 和下载速度为 0 的线程
				pcsverbose.Verbosef("DEBUG: monitor: start reload.\n")
				for _, worker := range mt.workers {
					mt.ResetWorker(worker)
				}
			} // end if 2
		case <-ticker2.C:
			// 加入新range
			mt.TryAddNewWork()
		} //end select
	} //end for
}

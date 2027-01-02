package transfer

import (
	"errors"
	"fmt"
	"github.com/qjfoidnh/BaiduPCS-Go/pcsutil/converter"
	"sync"
	"sync/atomic"
)

type (
	//RangeList 请求范围列表
	RangeList []*Range

	//RangeListGen Range 生成器
	RangeListGen struct {
		total        int64
		begin        int64
		blockSize    int64
		parallel     int
		count        int // 已生成次数
		rangeGenMode RangeGenMode
		mu           sync.Mutex
	}
)

const (
	// DefaultBlockSize 默认的BlockSize
	DefaultBlockSize = 256 * converter.KB
)

var (
	// ErrUnknownRangeGenMode RangeGenMode 非法
	ErrUnknownRangeGenMode = errors.New("Unknown RangeGenMode")
)

// Len 长度
func (r *Range) Len() int64 {
	return r.LoadEnd() - r.LoadBegin()
}

// LoadBegin 读取Begin, 原子操作
func (r *Range) LoadBegin() int64 {
	return atomic.LoadInt64(&r.Begin)
}

// AddBegin 增加Begin, 原子操作
func (r *Range) AddBegin(i int64) (newi int64) {
	return atomic.AddInt64(&r.Begin, i)
}

// LoadEnd 读取End, 原子操作
func (r *Range) LoadEnd() int64 {
	return atomic.LoadInt64(&r.End)
}

// StoreBegin 储存End, 原子操作
func (r *Range) StoreBegin(end int64) {
	atomic.StoreInt64(&r.Begin, end)
}

// StoreEnd 储存End, 原子操作
func (r *Range) StoreEnd(end int64) {
	atomic.StoreInt64(&r.End, end)
}

// ShowDetails 显示Range细节
func (r *Range) ShowDetails() string {
	return fmt.Sprintf("{%d-%d}", r.LoadBegin(), r.LoadEnd())
}

// Len 获取所有的Range的剩余长度
func (rl *RangeList) Len() int64 {
	var l int64
	for _, wrange := range *rl {
		if wrange == nil {
			continue
		}
		l += wrange.Len()
	}
	return l
}

// NewRangeListGenDefault 初始化默认Range生成器, 根据parallel平均生成
func NewRangeListGenDefault(totalSize, begin int64, count, parallel int) *RangeListGen {
	return &RangeListGen{
		total:        totalSize,
		begin:        begin,
		parallel:     max(1, parallel),
		count:        count,
		rangeGenMode: RangeGenMode_Default,
	}
}

// NewRangeListGenBlockSize 初始化Range生成器, 根据blockSize生成
func NewRangeListGenBlockSize(totalSize, begin, blockSize int64) *RangeListGen {
	if blockSize <= 0 {
		blockSize = DefaultBlockSize
	}
	return &RangeListGen{
		total:        totalSize,
		begin:        begin,
		blockSize:    blockSize,
		rangeGenMode: RangeGenMode_BlockSize,
	}
}

// RangeGenMode 返回Range生成方式
func (gen *RangeListGen) RangeGenMode() RangeGenMode {
	return gen.rangeGenMode
}

// RangeCount 返回预计生成的Range数量
func (gen *RangeListGen) RangeCount() int {
	gen.mu.Lock()
	defer gen.mu.Unlock()
	left := gen.total - gen.begin
	if left <= 0 {
		return 0
	}
	count := 1 + (left-1)/gen.blockSizeLocked()
	if gen.rangeGenMode == RangeGenMode_Default {
		count = min(count, int64(max(1, gen.parallel-gen.count)))
	}
	return int(count)
}

func (gen *RangeListGen) LoadBegin() int64 {
	gen.mu.Lock()
	defer gen.mu.Unlock()
	return gen.begin
}

func (gen *RangeListGen) blockSizeLocked() int64 {
	if gen.blockSize <= 0 {
		gen.blockSize = max(256*converter.KB, (gen.total-gen.begin)/int64(max(1, gen.parallel)))
	}
	return gen.blockSize
}

func (gen *RangeListGen) LoadBlockSize() int64 {
	gen.mu.Lock()
	defer gen.mu.Unlock()
	return gen.blockSizeLocked()
}

func (gen *RangeListGen) IsDone() bool { return gen.LoadBegin() >= gen.total }

// GenRange reserves a disjoint half-open interval, including the final remainder.
func (gen *RangeListGen) GenRange() (int, *Range) {
	return gen.GenRangeSize(0)
}

// GenRangeSize reserves a larger contiguous span without changing the
// checkpoint's base block size. Fixed-count partitions retain their layout.
func (gen *RangeListGen) GenRangeSize(size int64) (int, *Range) {
	gen.mu.Lock()
	defer gen.mu.Unlock()
	if gen.begin >= gen.total {
		return gen.count, nil
	}
	i := gen.count
	block := gen.blockSizeLocked()
	if gen.rangeGenMode == RangeGenMode_BlockSize {
		block = max(block, size)
	}
	end := gen.begin + min(gen.total-gen.begin, block)
	if gen.rangeGenMode == RangeGenMode_Default && i+1 >= gen.parallel {
		end = gen.total
	}
	r := &Range{Begin: gen.begin, End: end}
	gen.begin = end
	gen.count++
	return i, r
}

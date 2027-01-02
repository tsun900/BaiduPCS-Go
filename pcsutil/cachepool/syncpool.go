package cachepool

import (
	"sync"
	"sync/atomic"
)

var syncPoolSize atomic.Int64

// SyncPool remains available for external callers. Downloads own their buffers.
var SyncPool = sync.Pool{New: func() any {
	size := syncPoolSize.Load()
	if size <= 0 {
		size = 64 << 10
	}
	return make([]byte, size)
}}

// SetSyncPoolSize sets the size of future allocations. Existing entries may
// still have their original capacity, as with any sync.Pool.
func SetSyncPoolSize(size int) { syncPoolSize.Store(int64(size)) }

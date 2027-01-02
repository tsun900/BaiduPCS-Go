package speeds

import (
	"sync"
	"time"
)

// RateLimit admits one window's worth of bytes. Stop releases all waiters.
type RateLimit struct {
	MaxRate  int64
	mu       sync.Mutex
	interval time.Duration
	count    int64
	timer    *time.Timer
	ready    chan struct{}
	stopped  bool
}

func NewRateLimit(maxRate int64) *RateLimit { return &RateLimit{MaxRate: maxRate} }

func (rl *RateLimit) SetInterval(interval time.Duration) {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	if interval <= 0 {
		interval = time.Second
	}
	rl.interval = interval
	if rl.timer != nil {
		if rl.timer.Stop() {
			rl.timer.Reset(interval)
		}
	}
}

func (rl *RateLimit) Stop() {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	rl.stopped = true
	if rl.timer != nil {
		rl.timer.Stop()
		rl.timer = nil
	}
	if rl.ready != nil {
		close(rl.ready)
		rl.ready = nil
	}
}

func (rl *RateLimit) reset() {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	if rl.stopped {
		return
	}
	rl.timer = nil
	rl.count = 0
	close(rl.ready)
	rl.ready = nil
}

func (rl *RateLimit) Add(n int64) {
	for {
		rl.mu.Lock()
		if rl.stopped || rl.MaxRate <= 0 || n <= 0 {
			rl.mu.Unlock()
			return
		}
		if rl.timer == nil {
			if rl.interval <= 0 {
				rl.interval = time.Second
			}
			rl.ready = make(chan struct{})
			rl.timer = time.AfterFunc(rl.interval, rl.reset)
		}
		if rl.count < rl.MaxRate {
			rl.count += n
			rl.mu.Unlock()
			return
		}
		ready := rl.ready
		rl.mu.Unlock()
		<-ready
	}
}

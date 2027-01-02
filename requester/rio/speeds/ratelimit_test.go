package speeds_test

import (
	"github.com/qjfoidnh/BaiduPCS-Go/requester/rio/speeds"
	"sync"
	"testing"
	"time"
)

func TestRateLimit(t *testing.T) {
	r := speeds.NewRateLimit(100)
	r.SetInterval(20 * time.Millisecond)
	start := time.Now()
	r.Add(101)
	r.Add(1)
	if time.Since(start) < 15*time.Millisecond {
		t.Fatal("limit bypassed")
	}
	r.SetInterval(time.Hour)
	r.Add(100)
	var wg sync.WaitGroup
	for range 64 {
		wg.Add(1)
		go func() { defer wg.Done(); r.Add(1) }()
	}
	r.Stop()
	r.Stop()
	wg.Wait()
}

package waitgroup

import (
	"sync/atomic"
	"testing"
)

func TestWg(t *testing.T) {
	w := NewWaitGroup(2)
	var n atomic.Int32
	for range 600 {
		w.AddDelta()
		go func() {
			defer w.Done()
			if w.Parallel() > 2 {
				t.Error("parallel limit exceeded")
			}
			n.Add(1)
		}()
	}
	w.Wait()
	if n.Load() != 600 {
		t.Fatal(n.Load())
	}
}

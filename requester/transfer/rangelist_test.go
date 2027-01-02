package transfer

import (
	"sync"
	"testing"
)

func TestConcurrentRanges(t *testing.T) {
	gen := NewRangeListGenBlockSize(10007, 5, 100)
	if gen.RangeCount() != 101 {
		t.Fatal(gen.RangeCount())
	}
	got := make(chan *Range, 110)
	var wg sync.WaitGroup
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for !gen.IsDone() {
				_, r := gen.GenRange()
				if r != nil {
					got <- r
				}
			}
		}()
	}
	wg.Wait()
	close(got)
	seen := make([]bool, 10007)
	for r := range got {
		for i := r.Begin; i < r.End; i++ {
			if seen[i] {
				t.Fatal("overlap")
			}
			seen[i] = true
		}
	}
	for i, ok := range seen {
		if (i >= 5) != ok {
			t.Fatal("gap", i)
		}
	}
	if NewRangeListGenBlockSize(10, 0, 0).RangeCount() != 1 {
		t.Fatal("default block size")
	}
}

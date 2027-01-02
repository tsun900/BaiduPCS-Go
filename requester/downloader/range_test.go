package downloader_test

import (
	"github.com/qjfoidnh/BaiduPCS-Go/requester/transfer"
	"testing"
)

func TestRangeListGen(t *testing.T) {
	for _, gen := range []*transfer.RangeListGen{transfer.NewRangeListGenDefault(1024, 0, 0, 10), transfer.NewRangeListGenBlockSize(1024, 0, 53)} {
		var pos int64
		for _, r := gen.GenRange(); r != nil; _, r = gen.GenRange() {
			if r.Begin != pos || r.End <= r.Begin || r.End > 1024 {
				t.Fatal(r)
			}
			pos = r.End
		}
		if pos != 1024 || !gen.IsDone() {
			t.Fatal(pos)
		}
	}
}

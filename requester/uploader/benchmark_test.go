package uploader

import "testing"

// 1,024 pending 4 MiB blocks represent a 4 GiB upload before any I/O.
func BenchmarkUploadPlan(b *testing.B) {
	state := &InstanceState{BlockList: SplitBlock(4<<30, 4<<20)}
	var u MultiUploader
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		u.workers = u.getWorkerListByInstanceState(state)
		if len(u.workers) != 1024 {
			b.Fatal(len(u.workers))
		}
	}
}

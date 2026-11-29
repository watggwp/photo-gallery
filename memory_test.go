package main

import "testing"

func TestPlanMemory(t *testing.T) {
	const gb = 1 << 30
	for _, c := range []struct {
		name    string
		total   uint64
		cpus    int
		workers int
		limitMB int64
	}{
		{"unknown RAM", 0, 8, 2, 512},
		{"1 GB, 4 cores", 1 * gb, 4, 1, 288},      // tiny box: one at a time
		{"2 GB, 4 cores", 2 * gb, 4, 3, 608},      // budget 512MB -> 3 jobs
		{"4 GB, 2 cores", 4 * gb, 2, 1, 1024},     // CPU-bound: leave a core free
		{"8 GB, 8 cores", 8 * gb, 8, 5, 1024},     // 5 jobs fit under the 1GB heap cap
		{"64 GB, 32 cores", 64 * gb, 32, 5, 1024}, // big machine: same cap
		{"512 MB, 1 core", gb / 2, 1, 1, 288},
	} {
		p := planMemory(c.total, c.cpus)
		if p.Workers != c.workers || p.Limit>>20 != c.limitMB {
			t.Errorf("%s: got %d workers, %d MB; want %d, %d MB", c.name, p.Workers, p.Limit>>20, c.workers, c.limitMB)
		}
		// the heap limit must leave room for the jobs it allows
		if p.Limit < int64(p.Workers)*jobMemory {
			t.Errorf("%s: limit %d MB too small for %d workers", c.name, p.Limit>>20, p.Workers)
		}
	}
	if totalMemory() == 0 {
		t.Log("RAM detection not available on this OS (falls back to safe defaults)")
	}
}

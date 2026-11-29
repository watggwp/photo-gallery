package main

import "runtime/debug"

// Thumbnail generation is the only memory-hungry part: decoding one large
// photo needs tens of MB (a 24MP JPEG is ~36MB of pixels before resizing).
// The plan keeps the server within about a quarter of the machine's RAM.
const (
	jobMemory = 160 << 20 // rough peak for one thumbnail job, incl. GC headroom
	minLimit  = 256 << 20
	maxLimit  = 1 << 30
)

type memPlan struct {
	Total   uint64 // physical RAM, 0 = unknown
	Workers int    // photos processed at the same time
	Limit   int64  // soft limit for the Go heap
}

func planMemory(total uint64, cpus int) memPlan {
	cores := max(1, cpus-1) // leave a core for serving pages
	if total == 0 {
		return memPlan{Workers: min(2, cores), Limit: 512 << 20}
	}
	budget := int64(total / 4)
	// never more jobs than fit under the heap cap, or the GC would thrash
	fit := int64(maxLimit-128<<20) / jobMemory
	workers := int(min(int64(cores), fit, max(1, budget/jobMemory)))
	limit := max(budget, int64(workers)*jobMemory+128<<20)
	return memPlan{Total: total, Workers: workers, Limit: min(maxLimit, max(minLimit, limit))}
}

// apply sets the heap limit (unless GOMEMLIMIT is set by hand) and the
// number of thumbnail workers.
func (p memPlan) apply(thumbs *ThumbStore, envLimitSet bool) {
	if !envLimitSet {
		debug.SetMemoryLimit(p.Limit)
	}
	thumbs.SetWorkers(p.Workers)
}

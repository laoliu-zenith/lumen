package render

import (
	"runtime"
	"sync"
)

// parallelRows runs fn once for every row in [0, rows). Small jobs stay on the
// calling goroutine; large jobs are split across a bounded number of workers
// so a single frame cannot create hundreds of goroutines on big machines.
// Workers write disjoint rows, so fn must not mutate shared state beyond its
// own row range.
func parallelRows(rows, threshold int, fn func(y int)) {
	if rows <= 0 {
		return
	}
	workers := runtime.GOMAXPROCS(0)
	if workers > 8 {
		workers = 8
	}
	if workers > rows {
		workers = rows
	}
	if rows < threshold || workers <= 1 {
		for y := 0; y < rows; y++ {
			fn(y)
		}
		return
	}
	chunk := (rows + workers - 1) / workers
	var wg sync.WaitGroup
	for start := 0; start < rows; start += chunk {
		end := start + chunk
		if end > rows {
			end = rows
		}
		wg.Add(1)
		go func(s, e int) {
			defer wg.Done()
			for y := s; y < e; y++ {
				fn(y)
			}
		}(start, end)
	}
	wg.Wait()
}

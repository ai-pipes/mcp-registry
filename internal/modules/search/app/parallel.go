package app

import "sync"

// workers is how many documents a bulk run indexes at once (Deps.Parallelism, at least one).
func (d Deps) workers() int { return max(d.Parallelism, 1) }

// forEach calls fn(i) for every i in [0, n), at most workers calls at once, starting them in index
// order. Before it starts a call it asks stop; once stop reports true no further call starts. It
// returns when every started call has returned. So every index below the first one not started has
// run: a run's "first error in order" is the same as a sequential run's. With one worker it is a
// plain loop.
func forEach(n, workers int, stop func() bool, fn func(i int)) {
	if workers <= 1 || n <= 1 {
		for i := range n {
			if stop() {
				return
			}
			fn(i)
		}
		return
	}
	var (
		mu   sync.Mutex
		next int
		wg   sync.WaitGroup
	)
	claim := func() (int, bool) {
		mu.Lock()
		defer mu.Unlock()
		if next >= n || stop() {
			return 0, false
		}
		i := next
		next++
		return i, true
	}
	for range min(workers, n) {
		wg.Go(func() {
			for {
				i, ok := claim()
				if !ok {
					return
				}
				fn(i)
			}
		})
	}
	wg.Wait()
}

// firstError is the error of the lowest index, or nil.
func firstError(errs []error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

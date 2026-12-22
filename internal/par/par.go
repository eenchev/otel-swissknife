// Package par runs calls to slow storage at the same time, with a limit.
package par

import "sync"

// Each runs f for 0 to n-1, at most limit at the same time, and returns
// when all are done.
func Each(n, limit int, f func(i int)) {
	sem := make(chan struct{}, max(limit, 1))
	var wg sync.WaitGroup
	for i := range n {
		sem <- struct{}{}
		wg.Go(func() {
			defer func() { <-sem }()
			f(i)
		})
	}
	wg.Wait()
}

package testutil

import (
	"context"
	"sync"
	"testing"
)

// Background runs run until the test ends, and waits for its end. Without
// the wait, run can still write to the folder of the test while the test
// removes it.
func Background(t *testing.T, run func(context.Context)) {
	t.Helper()
	var wg sync.WaitGroup
	wg.Go(func() { run(t.Context()) })
	t.Cleanup(wg.Wait) // the context ends before the cleanup
}

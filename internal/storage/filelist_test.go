package storage

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// Main lists the capture store while an analyzer removes old segments: a
// file that is gone during the walk is not an error.
func TestListWhileFilesGo(t *testing.T) {
	f := &fileBlobs{dir: t.TempDir()}
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			dir := filepath.Join(f.dir, "p", strconv.Itoa(i%8))
			_ = os.MkdirAll(dir, 0o700)
			for j := range 20 {
				_ = os.WriteFile(filepath.Join(dir, strconv.Itoa(j)), nil, 0o600)
			}
			_ = os.RemoveAll(dir)
		}
	}()
	for range 2000 {
		if _, err := f.list("p/"); err != nil {
			t.Errorf("list: %v", err)
			break
		}
	}
	close(stop)
	<-done
}

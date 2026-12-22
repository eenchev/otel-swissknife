package memlimit

import (
	"os"
	"path/filepath"
	"runtime/debug"
	"testing"
)

func TestSet(t *testing.T) {
	old := debug.SetMemoryLimit(-1)
	t.Cleanup(func() { debug.SetMemoryLimit(old) })
	const v2, v1 = "memory.max", "memory/memory.limit_in_bytes"
	for name, c := range map[string]struct {
		file, text, env string
		want            int64
	}{
		"v2":       {file: v2, text: "1000000000\n", want: 900000000},
		"v1":       {file: v1, text: "2000000000\n", want: 1800000000},
		"v2 none":  {file: v2, text: "max\n"},
		"v1 none":  {file: v1, text: "9223372036854771712\n"},
		"env wins": {file: v2, text: "1000000000\n", env: "1GiB"},
		"no files": {file: "other", text: "1"},
	} {
		t.Run(name, func(t *testing.T) {
			debug.SetMemoryLimit(old)
			t.Setenv("GOMEMLIMIT", c.env)
			root := t.TempDir()
			p := filepath.Join(root, c.file)
			if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(c.text), 0o600); err != nil {
				t.Fatal(err)
			}
			if got := Set(root); got != c.want {
				t.Errorf("limit %d, want %d", got, c.want)
			}
			want := c.want
			if want == 0 {
				want = old
			}
			if got := debug.SetMemoryLimit(-1); got != want {
				t.Errorf("the runtime has the limit %d, want %d", got, want)
			}
		})
	}
}

package selftel

import "github.com/eenchev/otel-swissknife/internal/procstat"

// runtimeFamilies are the Go runtime and process metrics.
func runtimeFamilies() []*Family {
	stats := procstat.Read()
	out := make([]*Family, len(stats))
	for i, s := range stats {
		out[i] = &Family{Name: s.Name, Help: s.Help, Counter: s.Counter}
		out[i].add(s.Value)
	}
	return out
}

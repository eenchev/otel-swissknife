// Package arrow adds OpenTelemetry Protocol with Apache Arrow (OTel Arrow)
// to the proxy: a receiver that decodes Arrow streams into OTLP requests,
// and an exporter that sends OTLP requests over an Arrow stream.
//
// The OTel Arrow library works on pdata. pdata stays in this package: the
// rest of the proxy sees OTLP protobuf bytes only.
package arrow

import (
	"slices"
	"strings"
	"sync"

	"github.com/eenchev/otel-swissknife/internal/compression"
	"github.com/eenchev/otel-swissknife/internal/model"
)

// Sides of the size stats.
const (
	// SideReceiver is data that the Arrow receiver decoded.
	SideReceiver = "receiver"
	// SideDestination is data that an Arrow destination encoded.
	SideDestination = "destination"
)

// SizeRow compares the size of the same data as Arrow and as plain OTLP.
type SizeRow struct {
	Side string `json:"side"`
	// Name is the destination name (empty for the receiver).
	Name   string       `json:"name"`
	Signal model.Signal `json:"signal"`
	// Batches counts the Arrow batches (BatchArrowRecords messages).
	Batches uint64 `json:"batches"`
	// ArrowBytes is the size of the BatchArrowRecords messages.
	ArrowBytes uint64 `json:"arrow_bytes"`
	// OTLPBytes is the size of the same data as OTLP protobuf export
	// requests.
	OTLPBytes uint64 `json:"otlp_bytes"`
	// OTLPZstdBytes is the size of the same OTLP requests after zstd
	// compression. The Arrow library compresses its records with zstd, thus
	// this is the fair comparison.
	OTLPZstdBytes uint64 `json:"otlp_zstd_bytes"`
	// Ratio is OTLPBytes / ArrowBytes (0 without Arrow bytes).
	Ratio float64 `json:"ratio"`
	// RatioZstd is OTLPZstdBytes / ArrowBytes (0 without Arrow bytes).
	RatioZstd float64 `json:"ratio_zstd"`
}

type sizeKey struct {
	side, name string
	sig        model.Signal
}

type sizeCounts struct{ batches, arrow, otlp, otlpZstd uint64 }

// SizeStats counts the Arrow and the OTLP bytes of each side, destination
// and signal. It is safe for concurrent use.
type SizeStats struct {
	mu sync.Mutex
	m  map[sizeKey]*sizeCounts
}

// Sizes are the size stats of the whole process.
var Sizes = &SizeStats{}

// Add counts one Arrow batch and the OTLP requests that it holds. It
// compresses each request with zstd to count the compressed size too.
func (s *SizeStats) Add(side, name string, sig model.Signal, arrowBytes int, otlp ...[]byte) {
	var plain, packed uint64
	for _, b := range otlp {
		z, _ := compression.Encode(compression.Zstd, b)
		plain += uint64(len(b))
		packed += uint64(len(z))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = map[sizeKey]*sizeCounts{}
	}
	k := sizeKey{side, name, sig}
	c := s.m[k]
	if c == nil {
		c = &sizeCounts{}
		s.m[k] = c
	}
	c.batches++
	c.arrow += uint64(max(arrowBytes, 0))
	c.otlp += plain
	c.otlpZstd += packed
}

// Rows returns the stats, sorted by side, name and signal. An empty sig
// returns every signal.
func (s *SizeStats) Rows(sig model.Signal) []SizeRow {
	s.mu.Lock()
	out := make([]SizeRow, 0, len(s.m))
	for k, c := range s.m {
		if sig != "" && k.sig != sig {
			continue
		}
		r := SizeRow{
			Side: k.side, Name: k.name, Signal: k.sig, Batches: c.batches, ArrowBytes: c.arrow, OTLPBytes: c.otlp,
			OTLPZstdBytes: c.otlpZstd,
		}
		if c.arrow > 0 {
			r.Ratio = float64(c.otlp) / float64(c.arrow)
			r.RatioZstd = float64(c.otlpZstd) / float64(c.arrow)
		}
		out = append(out, r)
	}
	s.mu.Unlock()
	order := map[model.Signal]int{model.Traces: 0, model.Metrics: 1, model.Logs: 2}
	slices.SortFunc(out, func(a, b SizeRow) int {
		switch {
		case a.Side != b.Side:
			return strings.Compare(b.Side, a.Side) // receiver first
		case a.Name != b.Name:
			return strings.Compare(a.Name, b.Name)
		}
		return order[a.Signal] - order[b.Signal]
	})
	return out
}

// Reset forgets all counts.
func (s *SizeStats) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m = nil
}

package arrow

import (
	"cmp"
	"slices"

	"github.com/eenchev/otel-swissknife/internal/model"
)

// Report is the Arrow and the OTLP sizes of the same data, and the state
// of the receiver streams.
type Report struct {
	Rows []SizeRow `json:"rows"`
	// Streams are the open and the refused streams of the receiver.
	Streams StreamReport `json:"streams"`
}

// ReportOf is the report of this process for sig ("" is all signals).
func ReportOf(sig model.Signal) Report {
	return Report{Rows: Sizes.Rows(sig), Streams: Streams.Report()}
}

// Reset forgets the counts of this process.
func Reset() {
	Sizes.Reset()
	Streams.ResetRefused()
}

// Empty tells whether the process has no Arrow traffic and no limit of
// the receiver streams.
func (r Report) Empty() bool { return len(r.Rows) == 0 && r.Streams == StreamReport{} }

func (r *SizeRow) key() sizeKey { return sizeKey{r.Side, r.Name, r.Signal} }

func (r *SizeRow) ratios() {
	r.Ratio, r.RatioZstd = 0, 0
	if r.ArrowBytes > 0 {
		r.Ratio = float64(r.OTLPBytes) / float64(r.ArrowBytes)
		r.RatioZstd = float64(r.OTLPZstdBytes) / float64(r.ArrowBytes)
	}
}

// Merge adds up the reports of more than one process, for sig ("" is all
// signals). Without a limit on one receiver, the sum has no limit.
func Merge(sig model.Signal, reports ...Report) Report {
	out := Report{Rows: []SizeRow{}}
	for i, r := range reports {
		for _, row := range r.Rows {
			if sig != "" && row.Signal != sig {
				continue
			}
			j := slices.IndexFunc(out.Rows, func(o SizeRow) bool { return o.key() == row.key() })
			if j < 0 {
				out.Rows = append(out.Rows, row)
				continue
			}
			o := &out.Rows[j]
			o.Batches += row.Batches
			o.ArrowBytes += row.ArrowBytes
			o.OTLPBytes += row.OTLPBytes
			o.OTLPZstdBytes += row.OTLPZstdBytes
			o.ratios()
		}
		s := &out.Streams
		if i > 0 && (s.Max == 0 || r.Streams.Max == 0) {
			s.Max = 0
		} else {
			s.Max += r.Streams.Max
		}
		s.Open += r.Streams.Open
		s.Refused += r.Streams.Refused
	}
	sortRows(out.Rows)
	return out
}

// Minus takes the counts of an earlier report of the same process off. A
// row without new batches goes away.
func (r Report) Minus(base Report) Report {
	out := Report{Rows: []SizeRow{}, Streams: r.Streams}
	out.Streams.Refused = max(0, r.Streams.Refused-base.Streams.Refused)
	for _, row := range r.Rows {
		i := slices.IndexFunc(base.Rows, func(b SizeRow) bool { return b.key() == row.key() })
		if i >= 0 && base.Rows[i].Batches <= row.Batches {
			b := base.Rows[i]
			row.Batches -= b.Batches
			row.ArrowBytes -= min(b.ArrowBytes, row.ArrowBytes)
			row.OTLPBytes -= min(b.OTLPBytes, row.OTLPBytes)
			row.OTLPZstdBytes -= min(b.OTLPZstdBytes, row.OTLPZstdBytes)
			row.ratios()
		}
		if row.Batches > 0 {
			out.Rows = append(out.Rows, row)
		}
	}
	return out
}

// sortRows sorts by side (receiver first), name and signal.
func sortRows(rows []SizeRow) {
	order := map[model.Signal]int{model.Traces: 0, model.Metrics: 1, model.Logs: 2}
	slices.SortFunc(rows, func(a, b SizeRow) int {
		return cmp.Or(cmp.Compare(b.Side, a.Side), cmp.Compare(a.Name, b.Name), order[a.Signal]-order[b.Signal])
	})
}

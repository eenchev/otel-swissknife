package arrow

import (
	"testing"

	"github.com/eenchev/otel-swissknife/internal/model"
)

func sizeRow(side, name string, sig model.Signal, n uint64) SizeRow {
	return SizeRow{Side: side, Name: name, Signal: sig, Batches: n, ArrowBytes: 10 * n, OTLPBytes: 40 * n, OTLPZstdBytes: 20 * n}
}

func TestReportMergeAndMinus(t *testing.T) {
	a := Report{
		Rows:    []SizeRow{sizeRow("destination", "x", model.Traces, 1), sizeRow("receiver", "", model.Logs, 2)},
		Streams: StreamReport{Open: 1, Max: 4, Refused: 3},
	}
	b := Report{Rows: []SizeRow{sizeRow("destination", "x", model.Traces, 2)}, Streams: StreamReport{Open: 2, Max: 8, Refused: 1}}
	m := Merge("", a, b)
	if len(m.Rows) != 2 || m.Rows[0].Side != "receiver" || m.Rows[1].Batches != 3 || m.Rows[1].Ratio != 4 ||
		m.Rows[1].RatioZstd != 2 || m.Streams != (StreamReport{Open: 3, Max: 12, Refused: 4}) {
		t.Fatalf("%+v", m)
	}
	if one := Merge(model.Logs, a, Report{}); len(one.Rows) != 1 || one.Streams.Max != 0 {
		t.Errorf("one signal, one receiver without a limit: %+v", one)
	}
	if empty := Merge(""); empty.Rows == nil || !empty.Empty() {
		t.Errorf("no report: %+v", empty)
	}
	later := Report{
		Rows:    []SizeRow{sizeRow("destination", "x", model.Traces, 5), sizeRow("receiver", "", model.Logs, 2)},
		Streams: StreamReport{Refused: 4},
	}
	d := later.Minus(a)
	if len(d.Rows) != 1 || d.Rows[0].Batches != 4 || d.Rows[0].ArrowBytes != 40 || d.Streams.Refused != 1 {
		t.Errorf("%+v", d)
	}
}

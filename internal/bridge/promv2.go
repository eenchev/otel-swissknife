package bridge

import (
	"errors"
	"math"

	"google.golang.org/protobuf/encoding/protowire"
)

// writeRequestV2 decodes remote write 2.0: Request{4 symbols,
// 5 TimeSeries{1 labels_refs, 2 samples, 3 histograms, 4 exemplars,
// 5 metadata}}. Labels and metadata strings are references into symbols.
func writeRequestV2(b []byte) ([]promSeries, error) {
	var symbols []string
	var raw [][]byte
	err := fields(b, func(num protowire.Number, typ protowire.Type, v []byte, _ uint64) error {
		switch {
		case num == 4 && typ == protowire.BytesType:
			symbols = append(symbols, string(v))
		case num == 5 && typ == protowire.BytesType:
			raw = append(raw, v)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	out := make([]promSeries, 0, len(raw))
	for _, ts := range raw {
		s, err := seriesV2(ts, symbols)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

var errSymbol = errors.New("label reference out of range")

// pairs resolves label references (name, value, name, value, ...).
func pairs(refs []uint64, symbols []string) ([][2]string, error) {
	if len(refs)%2 == 1 {
		return nil, errors.New("odd number of label references")
	}
	out := make([][2]string, 0, len(refs)/2)
	for i := 0; i < len(refs); i += 2 {
		if refs[i] >= uint64(len(symbols)) || refs[i+1] >= uint64(len(symbols)) {
			return nil, errSymbol
		}
		out = append(out, [2]string{symbols[refs[i]], symbols[refs[i+1]]})
	}
	return out, nil
}

func symbol(ref uint64, symbols []string) string {
	if ref < uint64(len(symbols)) {
		return symbols[ref]
	}
	return ""
}

func seriesV2(b []byte, symbols []string) (promSeries, error) {
	var s promSeries
	err := fields(b, func(num protowire.Number, typ protowire.Type, v []byte, x uint64) error {
		var err error
		switch int(num) {
		case 1:
			var refs []uint64
			if refs, err = repeated(typ, v, x, false); err == nil {
				var l [][2]string
				l, err = pairs(refs, symbols)
				s.labels = append(s.labels, l...)
			}
		case 2:
			var smp promSample
			smp, err = sample(v)
			s.samples = append(s.samples, smp)
		case 3:
			var h promHist
			h, err = histogram(v)
			s.histograms = append(s.histograms, h)
		case 4:
			var e promExemplar
			e, err = exemplarV2(v, symbols)
			s.exemplars = append(s.exemplars, e)
		case 5:
			err = s.metadataV2(v, symbols)
		}
		return err
	})
	return s, err
}

// exemplarV2 reads Exemplar{1 labels_refs, 2 value, 3 timestamp}.
func exemplarV2(b []byte, symbols []string) (promExemplar, error) {
	var e promExemplar
	err := fields(b, func(num protowire.Number, typ protowire.Type, v []byte, x uint64) error {
		switch int(num) {
		case 1:
			refs, err := repeated(typ, v, x, false)
			if err != nil {
				return err
			}
			l, err := pairs(refs, symbols)
			e.labels = append(e.labels, l...)
			return err
		case 2:
			e.value = math.Float64frombits(x)
		case 3:
			e.ms = int64(x) //nolint:gosec // int64 on the wire
		}
		return nil
	})
	return e, err
}

// metadataV2 reads Metadata{1 type, 3 help_ref, 4 unit_ref}.
func (s *promSeries) metadataV2(b []byte, symbols []string) error {
	return fields(b, func(num protowire.Number, _ protowire.Type, _ []byte, x uint64) error {
		switch int(num) {
		case 1:
			s.mtype = x
		case 3:
			s.help = symbol(x, symbols)
		case 4:
			s.unit = symbol(x, symbols)
		}
		return nil
	})
}

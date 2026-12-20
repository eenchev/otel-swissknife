package spanmetrics

import (
	"strconv"
	"strings"
)

// maxAdjusted is 2^56, the range of OpenTelemetry sampling thresholds.
const maxAdjusted = uint64(1) << 56

// adjustedCount is the number of spans that a span stands for, from the
// sampling threshold (ot=th:) of its W3C trace state, as in the
// connector. adjusted is true when the trace state has a threshold. The
// connector rounds a count that is not whole at random; the preview
// rounds it to the nearest whole number, which has the same mean.
func adjustedCount(traceState string) (count uint64, adjusted bool) {
	th, ok := threshold(traceState)
	if !ok {
		return 1, false
	}
	den := maxAdjusted - th
	q, r := maxAdjusted/den, maxAdjusted%den
	if 2*r >= den {
		q++
	}
	return q, true
}

// threshold reads the th value of the ot member: 1 to 14 hex digits,
// filled with zeros on the right to 56 bits.
func threshold(traceState string) (uint64, bool) {
	for member := range strings.SplitSeq(traceState, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(member), "=")
		if !ok || k != "ot" {
			continue
		}
		for field := range strings.SplitSeq(v, ";") {
			hex, ok := strings.CutPrefix(field, "th:")
			if !ok || hex == "" || len(hex) > 14 {
				continue
			}
			n, err := strconv.ParseUint(hex, 16, 64)
			if err != nil {
				return 0, false
			}
			return n << (4 * (14 - len(hex))), true
		}
	}
	return 0, false
}

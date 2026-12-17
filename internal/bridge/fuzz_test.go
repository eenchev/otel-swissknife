package bridge

import (
	"testing"

	"github.com/klauspost/compress/s2"
)

// FuzzDecoders sends changed input to the hand-written decoders. A bad
// input must give an error, never a panic: the Jaeger UDP and gRPC
// receivers do not recover a panic, and the proxy stops.
func FuzzDecoders(f *testing.F) {
	rw, _ := s2.Decode(nil, remoteWrite(timeSeries([][2]string{{"__name__", "up"}, {"job", "db"}}, 1, 1)))
	for kind, seed := range [][]byte{
		compactBatch(), compactBatch(), compactBatch(),
		[]byte(`[{"traceId":"0102","id":"03","name":"x","tags":{"a":"b"}}]`), rw, rw,
	} {
		f.Add(uint8(kind), seed)
	}
	f.Fuzz(func(_ *testing.T, kind uint8, b []byte) {
		switch kind % 7 {
		case 0:
			_, _ = JaegerAgent(b, true)
		case 1:
			_, _ = JaegerAgent(b, false)
		case 2:
			_, _ = Jaeger(b)
		case 3:
			_, _ = Zipkin(b)
		case 4:
			_, _, _ = PrometheusRemoteWrite(s2.EncodeSnappy(nil, b), 1<<20, false)
		case 5:
			_, _, _ = PrometheusRemoteWrite(s2.EncodeSnappy(nil, b), 1<<20, true)
		case 6:
			_, _ = JaegerProto(b)
		}
	})
}

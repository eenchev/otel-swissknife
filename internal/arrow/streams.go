package arrow

import (
	"sync/atomic"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// DefaultMaxStreams is the default limit of open receiver streams. Each
// stream can use up to the 70 MiB memory limit of its decoder, thus 32
// streams use at most about 2.2 GiB.
const DefaultMaxStreams = 32

// refuseDelay is the wait before the answer to a refused stream.
var refuseDelay = time.Second

// StreamStats counts the open and the refused streams of the receiver.
type StreamStats struct {
	open, refused atomic.Int64
	max           atomic.Int64 // 0: no limit
}

// Streams are the stream stats of the whole process.
var Streams = &StreamStats{}

// StreamReport is the state of the receiver streams.
type StreamReport struct {
	Open    int64 `json:"open"`
	Max     int64 `json:"max"`
	Refused int64 `json:"refused"`
}

// SetMax sets the limit of open streams; 0 or less is no limit.
func (s *StreamStats) SetMax(n int) { s.max.Store(int64(max(n, 0))) }

// Report returns the counts.
func (s *StreamStats) Report() StreamReport {
	return StreamReport{Open: s.open.Load(), Max: s.max.Load(), Refused: s.refused.Load()}
}

// ResetRefused sets the refused count to zero.
func (s *StreamStats) ResetRefused() { s.refused.Store(0) }

// acquire opens a stream, or returns a ResourceExhausted error when the
// limit is reached. The caller calls release when the stream ends.
func (s *StreamStats) acquire() error {
	n := s.open.Add(1)
	if m := s.max.Load(); m > 0 && n > m {
		s.open.Add(-1)
		s.refused.Add(1)
		return status.Errorf(codes.ResourceExhausted,
			"too many open OTel Arrow streams (limit %d); retry later or send OTLP", m)
	}
	return nil
}

func (s *StreamStats) release() { s.open.Add(-1) }

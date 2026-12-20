package api

import "testing"

// The streams have a cap, and CloseStreams ends them all, also twice.
func TestStreamsCapAndClose(t *testing.T) {
	s := &Server{}
	var done <-chan struct{}
	for range maxStreams {
		d, ok := s.streams.enter()
		if !ok {
			t.Fatal("refused below the cap")
		}
		done = d
	}
	if _, ok := s.streams.enter(); ok {
		t.Error("a stream over the cap")
	}
	s.streams.leave()
	if _, ok := s.streams.enter(); !ok {
		t.Error("refused after one left")
	}
	s.CloseStreams()
	s.CloseStreams()
	select {
	case <-done:
	default:
		t.Error("streams not ended")
	}
}

// A pending row is followed until it has its answer, and the oldest go
// when too many wait.
func TestFeedStateFollow(t *testing.T) {
	st := &feedState{pending: map[uint64]string{}}
	for i := range maxPending + 5 {
		st.follow(uint64(i + 1))
	}
	if len(st.order) != maxPending || len(st.pending) != maxPending || st.order[0] != 6 {
		t.Errorf("followed %d, first %d", len(st.order), st.order[0])
	}
}

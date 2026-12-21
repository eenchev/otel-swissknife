package analyzer

import (
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/ingest"
)

func TestBadRing(t *testing.T) {
	var r badRing
	if got := r.list(); len(got) != 0 {
		t.Fatalf("empty ring: %v", got)
	}
	now := time.Now()
	for i := range 3 {
		r.add(&ingest.Event{ID: strconv.Itoa(i)}, errors.New("x"), now)
	}
	if got := r.list(); len(got) != 3 || got[0].ID != "2" || got[2].ID != "0" {
		t.Fatalf("3 events: %+v", got)
	}
	for i := 3; i < 25; i++ {
		r.add(&ingest.Event{ID: strconv.Itoa(i)}, errors.New(strings.Repeat("e", 500)), now)
	}
	got := r.list()
	if len(got) != keepBad || got[0].ID != "24" || got[keepBad-1].ID != "15" {
		t.Fatalf("full ring: first %s last %s len %d", got[0].ID, got[len(got)-1].ID, len(got))
	}
	if n := len(got[0].Error); n > maxBadErr+len("…") {
		t.Fatalf("error not cut: %d", n)
	}
}

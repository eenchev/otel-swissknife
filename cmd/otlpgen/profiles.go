package main

import (
	"time"

	colprofilespb "go.opentelemetry.io/proto/otlp/collector/profiles/v1development"

	"github.com/eenchev/otel-swissknife/internal/numutil"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

// stacks are the call stacks of the synthetic CPU profiles, leaf first.
var stacks = [][]string{
	{"json.Unmarshal", "handleCheckout", "http.serve", "main"},
	{"sql.Query", "handleCheckout", "http.serve", "main"},
	{"crypto/tls.Read", "http.serve", "main"},
	{"runtime.gcBgMarkWorker"},
}

// profiles makes one CPU profile with a random value for each stack.
func (*gen) profiles() *colprofilespb.ExportProfilesServiceRequest {
	samples := make([]testutil.Stack, 0, len(stacks))
	for _, s := range stacks {
		samples = append(samples, testutil.Stack{Frames: s, Value: int64(1+numutil.IntN(50)) * 10_000_000})
	}
	req := testutil.Profiles(pick(services), "cpu/nanoseconds", 1, samples...)
	p := req.ResourceProfiles[0].ScopeProfiles[0].Profiles[0]
	p.ProfileId = id(16)
	p.TimeUnixNano = numutil.U64(time.Now().Add(-10 * time.Second).UnixNano())
	return req
}

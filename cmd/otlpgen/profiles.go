package main

import (
	"time"

	colprofilespb "go.opentelemetry.io/proto/otlp/collector/profiles/v1development"

	"github.com/eenchev/otel-swissknife/internal/numutil"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

// stacks are the call stacks of the synthetic CPU profiles, leaf first.
var stacks = [][]string{
	{"encoding/json.(*decodeState).object", "encoding/json.Unmarshal", "shop.handleCheckout", "net/http.HandlerFunc.ServeHTTP", "net/http.(*conn).serve", "runtime.goexit"},
	{"runtime.mallocgc", "encoding/json.Marshal", "shop.handleCheckout", "net/http.HandlerFunc.ServeHTTP", "net/http.(*conn).serve", "runtime.goexit"},
	{"syscall.Syscall", "database/sql.(*DB).QueryContext", "shop.loadCart", "shop.handleCheckout", "net/http.HandlerFunc.ServeHTTP", "net/http.(*conn).serve", "runtime.goexit"},
	{"database/sql.(*Rows).Next", "shop.loadCart", "shop.handleCheckout", "net/http.HandlerFunc.ServeHTTP", "net/http.(*conn).serve", "runtime.goexit"},
	{"crypto/aes.encryptBlock", "crypto/tls.(*Conn).Write", "net/http.(*response).Write", "shop.handleProducts", "net/http.HandlerFunc.ServeHTTP", "net/http.(*conn).serve", "runtime.goexit"},
	{"crypto/tls.(*Conn).Read", "net/http.(*conn).readRequest", "net/http.(*conn).serve", "runtime.goexit"},
	{"runtime.scanobject", "runtime.gcDrain", "runtime.gcBgMarkWorker", "runtime.goexit"},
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

package otlpgen

import (
	"time"

	colprofilespb "go.opentelemetry.io/proto/otlp/collector/profiles/v1development"

	"github.com/eenchev/otel-swissknife/internal/numutil"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

// The outer frames that many stacks share, leaf first.
var (
	serve    = []string{"net/http.(*conn).serve", "runtime.goexit"}
	handler  = append([]string{"net/http.HandlerFunc.ServeHTTP"}, serve...)
	checkout = append([]string{"shop.handleCheckout"}, handler...)
	cart     = append([]string{"shop.loadCart"}, checkout...)
)

// under puts leaf frames on top of the outer frames.
func under(outer []string, leaf ...string) []string { return append(leaf, outer...) }

// stacks are the call stacks of the synthetic CPU profiles, leaf first.
var stacks = [][]string{
	under(checkout, "encoding/json.(*decodeState).object", "encoding/json.Unmarshal"),
	under(checkout, "runtime.mallocgc", "encoding/json.Marshal"),
	under(cart, "syscall.Syscall", "database/sql.(*DB).QueryContext"),
	under(cart, "database/sql.(*Rows).Next"),
	under(handler, "crypto/aes.encryptBlock", "crypto/tls.(*Conn).Write", "net/http.(*response).Write",
		"shop.handleProducts"),
	under(serve, "crypto/tls.(*Conn).Read", "net/http.(*conn).readRequest"),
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

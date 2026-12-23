package pii

import (
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/testutil"
)

// The cheap test before an expression must not hide a match of it.
func TestPreTestsHideNoMatch(t *testing.T) {
	values := []string{
		"4111 1111 1111 1111", "4111-1111-1111-1111", "4111111111111", "id 123-45-6789", "123-45-6789", "GB82WEST12345698765432",
		"x DE89370400440532013000", "xoxb-1234567890", "ghp_" + strings.Repeat("a", 36), "github_pat_" + strings.Repeat("a", 22),
		"10.12.13.14", "from 192.168.0.1:80", "glpat-" + strings.Repeat("a", 20), "sk_live_" + strings.Repeat("a", 16), "AKIA" + strings.Repeat("A", 16),
	}
	const letters = "0123456789 -AZaz_.4111-"
	for range 30_000 {
		b := []byte(values[rand.IntN(len(values))])
		for range rand.IntN(4) {
			b[rand.IntN(len(b))] = letters[rand.IntN(len(letters))]
		}
		s := strings.Repeat("z ", rand.IntN(2)) + string(b) + strings.Repeat(" 1", rand.IntN(2))
		for _, d := range detectors {
			if d.pre != nil && d.re.MatchString(s) && (classesOf(s)&d.need != d.need || !d.pre(s)) {
				t.Fatalf("%s: the test hides %q", d.kind, s)
			}
		}
	}
	for _, v := range values {
		found := false
		for _, d := range detectors {
			found = found || d.re.MatchString(v) && d.pre(v)
		}
		if !found {
			t.Errorf("nothing finds %q", v)
		}
	}
}

// BenchmarkItem scans a span with usual attributes and no finding.
func BenchmarkItem(b *testing.B) {
	d := New()
	msg := testutil.Traces("shop", testutil.Span(1, 1, 0, "GET /cart/{id}", 2, 5, false,
		testutil.Str("http.request.method", "GET"), testutil.Str("url.full", "https://shop.example.com/cart/8f14e45f-ceea-467f-a0e6-1b2c3d4e5f60?x=1"),
		testutil.Str("session.id", "0194f3c2a1b04a7e9c1d2e3f4a5b6c7d"), testutil.Str("db.query.text", "SELECT id, name, price FROM cart_items WHERE cart_id = $1 ORDER BY position"),
		testutil.Str("host.name", "ip-10-12-13-14.eu-west-1.compute.internal"), testutil.Str("time", "2026-12-23T07:21:57Z")))
	b.ReportAllocs()
	for b.Loop() {
		s := d.Begin()
		model.Scan(msg, nil, s.Item)
		s.Done()
	}
}

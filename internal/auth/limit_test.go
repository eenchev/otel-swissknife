package auth

import (
	"net/http"
	"testing"
	"time"
)

func TestFailedSignInsAreLimited(t *testing.T) {
	a := basicAuth(t)
	now := time.Unix(1000, 0)
	a.now = func() time.Time { return now }
	h := a.Wrap(okHandler)
	from := func(addr, user, pass string) func(*http.Request) {
		return func(r *http.Request) { r.RemoteAddr = addr; r.SetBasicAuth(user, pass) }
	}
	for i := range maxFails {
		if w := do(h, "/", from("10.0.0.1:1", "plain", "wrong")); w.Code != 401 {
			t.Fatalf("fail %d: %d", i, w.Code)
		}
	}
	// Over the limit: also the right password gets 429, on /auth/me too.
	w := do(h, "/", from("10.0.0.1:2", "plain", "plain-pw"))
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "61" {
		t.Fatalf("blocked: %d %v", w.Code, w.Header())
	}
	if w := do(h, "/auth/me", from("10.0.0.1:3", "plain", "plain-pw")); w.Code != http.StatusTooManyRequests {
		t.Errorf("me blocked: %d", w.Code)
	}
	// Another address is not blocked.
	if w := do(h, "/", from("10.0.0.2:1", "plain", "plain-pw")); w.Code != 200 {
		t.Errorf("other address: %d", w.Code)
	}
	// After the window, the address can sign in again.
	now = now.Add(failWindow)
	if w := do(h, "/", from("10.0.0.1:4", "plain", "plain-pw")); w.Code != 200 {
		t.Errorf("after the window: %d", w.Code)
	}
}

func TestLimiterTableIsCapped(t *testing.T) {
	var l limiter
	now := time.Unix(0, 0)
	for i := range maxTracked + 1 {
		l.fail(string(rune(i)), now)
	}
	if len(l.fails) > maxTracked {
		t.Errorf("tracked %d addresses", len(l.fails))
	}
	if got := clientAddr(&http.Request{RemoteAddr: "no-port"}); got != "no-port" {
		t.Errorf("clientAddr: %q", got)
	}
}

func TestUnknownNameChecksAHash(t *testing.T) {
	a := basicAuth(t)
	if a.dummyHash == nil {
		t.Fatal("no dummy hash with a password_hash user")
	}
	if a.checkBasic("nobody", "hashed-pw") {
		t.Error("unknown user signed in")
	}
}

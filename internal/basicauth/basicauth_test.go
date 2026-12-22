package basicauth

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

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
	h, err := bcrypt.GenerateFromPassword([]byte("hashed-pw"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	c, err := New([]User{{Name: "plain", Password: "plain-pw"}, {Name: "hashed", Hash: string(h)}})
	if err != nil {
		t.Fatal(err)
	}
	if c.dummyHash == nil {
		t.Fatal("no dummy hash with a password_hash user")
	}
	for _, x := range []struct {
		name, pass string
		ok         bool
	}{
		{"nobody", "hashed-pw", false},
		{"hashed", "hashed-pw", true},
		{"hashed", "plain-pw", false},
		{"plain", "plain-pw", true},
		{"plain", "", false},
	} {
		r := httptest.NewRequest(http.MethodGet, "/", http.NoBody)
		r.SetBasicAuth(x.name, x.pass)
		if name, ok, wait := c.Check(r); ok != x.ok || wait != 0 || (ok && name != x.name) {
			t.Errorf("%+v: %q %v %v", x, name, ok, wait)
		}
	}
	if _, ok, _ := c.Check(httptest.NewRequest(http.MethodGet, "/", http.NoBody)); ok {
		t.Error("a request without a header signed in")
	}
}

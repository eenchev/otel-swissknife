package auth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/eenchev/otel-swissknife/internal/config"
)

var okHandler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("app")) })

func basicAuth(t *testing.T) *Auth {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte("hashed-pw"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	a, err := New(config.UIAuth{Basic: &config.BasicAuth{Users: []config.BasicUser{
		{Username: "plain", Password: "plain-pw"}, {Username: "hash", PasswordHash: string(hash)},
	}}, SessionTTL: config.Duration(time.Hour)}, "/livez")
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func do(h http.Handler, path string, prep func(*http.Request)) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, path, http.NoBody)
	if prep != nil {
		prep(r)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestBasic(t *testing.T) {
	h := basicAuth(t).Wrap(okHandler)
	cases := []struct {
		path, user, pass string
		want             int
	}{
		{"/livez", "", "", 200},
		{"/api/v1/stats", "", "", 401},
		{"/", "plain", "plain-pw", 200},
		{"/", "plain", "wrong", 401},
		{"/", "hash", "hashed-pw", 200},
		{"/", "hash", "plain-pw", 401},
		{"/", "nobody", "x", 401},
	}
	for _, c := range cases {
		w := do(h, c.path, func(r *http.Request) {
			if c.user != "" {
				r.SetBasicAuth(c.user, c.pass)
			}
		})
		if w.Code != c.want {
			t.Errorf("%s %s: %d, want %d", c.path, c.user, w.Code, c.want)
		}
		if w.Code == 401 && !strings.HasPrefix(w.Header().Get("WWW-Authenticate"), "Basic") {
			t.Errorf("%s: no basic challenge", c.path)
		}
	}
	w := do(h, "/auth/me", func(r *http.Request) { r.SetBasicAuth("plain", "plain-pw") })
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"method":"basic"`) {
		t.Errorf("me: %d %s", w.Code, w.Body)
	}
	if w := do(h, "/auth/me", nil); w.Code != 401 {
		t.Errorf("me without sign-in: %d", w.Code)
	}
	if w := do(h, "/auth/logout", nil); w.Code != http.StatusFound || !strings.Contains(w.Header().Get("Set-Cookie"), "Max-Age=0") {
		t.Errorf("logout: %d %v", w.Code, w.Header())
	}
}

func TestSessionToken(t *testing.T) {
	a := basicAuth(t)
	now := time.Unix(1000, 0)
	a.now = func() time.Time { return now }
	tok := a.sign(sessionCookie, "me@example.com", time.Minute)
	if v, ok := a.verify(sessionCookie, tok); !ok || v != "me@example.com" {
		t.Fatalf("verify %q %v", v, ok)
	}
	h := a.Wrap(okHandler)
	if w := do(h, "/", func(r *http.Request) { r.AddCookie(&http.Cookie{Name: sessionCookie, Value: tok}) }); w.Code != 200 {
		t.Errorf("session cookie: %d", w.Code)
	}
	for _, bad := range []string{"", "x", tok + "x", "Zm9v." + a.mac(sessionCookie, "Zm9v"), "!!." + a.mac(sessionCookie, "!!")} {
		if _, ok := a.verify(sessionCookie, bad); ok {
			t.Errorf("accepted %q", bad)
		}
	}
	now = now.Add(2 * time.Minute)
	if _, ok := a.verify(sessionCookie, tok); ok {
		t.Error("accepted an expired token")
	}
	other, _ := New(config.UIAuth{SessionSecret: strings.Repeat("s", 32)})
	if _, ok := other.verify(sessionCookie, tok); ok {
		t.Error("accepted another secret")
	}
}

func TestCookieSecure(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/", http.NoBody)
	if cookie(r, "c", "v", 1).Secure {
		t.Error("secure over http")
	}
	r.Header.Set("X-Forwarded-Proto", "https")
	if c := cookie(r, "c", "v", 1); !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode {
		t.Errorf("cookie %+v", c)
	}
}

func TestOffAnswersMeWithNoContent(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	h := Off(next)
	for path, want := range map[string]int{"/auth/me": http.StatusNoContent, "/api/v1/stats": http.StatusTeapot} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, http.NoBody))
		if rec.Code != want {
			t.Errorf("%s: got %d, want %d", path, rec.Code, want)
		}
	}
}

// The handler sees the signed-in user (for the actor of a command).
func TestUserInContext(t *testing.T) {
	var got *User
	h := basicAuth(t).Wrap(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = UserOf(r.Context()) }))
	do(h, "/api/v1/stats", func(r *http.Request) { r.SetBasicAuth("plain", "plain-pw") })
	if got == nil || got.Name != "plain" || got.Method != "basic" {
		t.Fatalf("user %+v", got)
	}
	if UserOf(t.Context()) != nil {
		t.Error("a context without sign-in has a user")
	}
}

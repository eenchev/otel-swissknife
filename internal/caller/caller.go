// Package caller carries the name of the user that a program acts for: the
// MCP server tells the proxy who its client is, for the audit.
package caller

import (
	"context"
	"fmt"
	"net/http"
	"strings"
)

// Header has the caller. It gives no rights: the proxy only shows it in the
// audit, next to the user that signed in.
const Header = "Otel-Swissknife-Caller"

const maxLen = 200

type key struct{}

// Wrap puts the caller of the header in the context of the request.
func Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(With(r.Context(), r.Header.Get(Header))))
	})
}

// With gives ctx with the caller. An empty name changes nothing.
func With(ctx context.Context, name string) context.Context {
	if name = Clean(name); name == "" {
		return ctx
	}
	return context.WithValue(ctx, key{}, name)
}

// Of is the caller of ctx, or empty.
func Of(ctx context.Context) string {
	s, _ := ctx.Value(key{}).(string)
	return s
}

// Clean makes a name safe for a header and a log line: other bytes than
// printable ASCII become %XX, and a long name is cut.
func Clean(s string) string {
	var b strings.Builder
	for _, c := range []byte(s[:min(len(s), maxLen)]) {
		if c < ' ' || c > '~' {
			fmt.Fprintf(&b, "%%%02X", c)
		} else {
			b.WriteByte(c)
		}
	}
	out := b.String()
	return strings.TrimSpace(out[:min(len(out), maxLen)])
}

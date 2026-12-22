package cluster

import (
	"testing"

	"github.com/eenchev/otel-swissknife/internal/auth"
	"github.com/eenchev/otel-swissknife/internal/caller"
)

// The audit shows the caller, but the caller gives no rights.
func TestActor(t *testing.T) {
	ctx := auth.WithUser(t.Context(), &auth.User{Name: "mcp", Method: "basic"})
	if got := Actor(ctx); got != "basic:mcp" {
		t.Error(got)
	}
	ctx = caller.With(ctx, "oauth:ann")
	if got := Actor(ctx); got != "basic:mcp for oauth:ann" {
		t.Error(got)
	}
	if got := SignedIn(ctx); got != "basic:mcp" {
		t.Error(got)
	}
	if got := Actor(caller.With(t.Context(), "basic:admin")); got != "anonymous for basic:admin" {
		t.Error(got)
	}
}

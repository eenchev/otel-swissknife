package receiver

import (
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/config"
)

func TestMerge(t *testing.T) {
	old, now := time.Unix(1, 0), time.Unix(2, 0)
	l := config.Listener{Listen: ":4318"}
	got := Merge(
		[]Status{{Kind: HTTP, Config: l, Running: true, Address: "a:1", Since: &old}, {Kind: GRPC}, {Kind: Arrow, Config: l, Running: true}},
		[]Status{{Kind: HTTP, Config: l, Error: "in use", Address: "b:1", Since: &now}, {Kind: GRPC, Config: l, Running: true}, {Kind: Arrow}},
	)
	if len(got) != 3 {
		t.Fatalf("%+v", got)
	}
	if h := got[0]; h.Running || h.Error != "in use" || h.Address != "a:1, b:1" || h.Since != &now {
		t.Errorf("http %+v", h)
	}
	if !got[1].Running || got[1].Config.Listen == "" || !got[2].Running {
		t.Errorf("a receiver that one proxy has: %+v", got[1:])
	}
}

func TestMergeSameAddress(t *testing.T) {
	st := []Status{{Kind: GRPC, Config: config.Listener{Listen: ":4317"}, Address: "[::]:4317"}}
	if got := Merge(st, st, st); got[0].Address != "[::]:4317" {
		t.Errorf("%+v", got)
	}
}

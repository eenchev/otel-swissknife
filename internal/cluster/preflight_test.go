package cluster

import (
	"errors"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/registry"
)

func newPreflight(t *testing.T) (*PreflightStore, *DesiredStore) {
	t.Helper()
	st, err := objstore.NewFile(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p, err := NewPreflightStore(st, "default", "ingestor")
	if err != nil {
		t.Fatal(err)
	}
	d, err := NewDesiredStore(st, "default", registry.RoleIngestor)
	if err != nil {
		t.Fatal(err)
	}
	return p, d
}

func asyncMode() config.DesiredSettings {
	m := "async"
	return config.DesiredSettings{ResponseMode: &m}
}

func TestPreflightAnswers(t *testing.T) {
	p, d := newPreflight(t)
	now := time.Now()
	members := []Member{{"ing-a", "b1"}, {"ing-b", "b1"}, {"ing-c", "b1"}}
	c := NewCandidate(0, asyncMode(), "ann", members, []string{"ing-off"}, now, 10*time.Second)
	if err := p.Create(t.Context(), c); err != nil {
		t.Fatal(err)
	}
	if err := p.Create(t.Context(), c); !errors.Is(err, objstore.ErrExists) {
		t.Fatalf("a candidate is immutable: %v", err)
	}
	ok := func(config.DesiredSettings, config.DesiredSettings) (string, error) { return "fp1", nil }
	no := func(config.DesiredSettings, config.DesiredSettings) (string, error) {
		return "fp2", errors.New("no such function")
	}
	for _, v := range []*Validator{
		{Store: p, Desired: d, Instance: "ing-a", Boot: "b1", AppVersion: "1.0", Check: ok},
		{Store: p, Desired: d, Instance: "ing-b", Boot: "b1", AppVersion: "0.9", Check: no},
		{Store: p, Desired: d, Instance: "ing-x", Boot: "b1", Check: ok}, // not a member
	} {
		if err := v.Step(t.Context(), now); err != nil {
			t.Fatal(err)
		}
		if err := v.Step(t.Context(), now); err != nil { // answers once
			t.Fatal(err)
		}
	}
	answers, err := p.Answers(t.Context(), c.ID)
	if err != nil || len(answers) != 2 {
		t.Fatalf("answers %+v %v", answers, err)
	}
	got := Evaluate(c, answers, nil, now)
	if got.Done || got.Passed {
		t.Fatalf("ing-c has not answered: %+v", got)
	}
	if got.Members[0].State != PreflightOK || got.Members[0].Fingerprint != "fp1" ||
		got.Members[1].State != PreflightRejected || got.Members[1].AppVersion != "0.9" ||
		got.Members[2].State != PreflightWaiting || len(got.Offline) != 1 {
		t.Fatalf("members %+v", got.Members)
	}
	late := Evaluate(c, answers, nil, now.Add(11*time.Second))
	if !late.Done || late.Members[2].State != PreflightTimedOut || len(late.Failing()) != 2 {
		t.Fatalf("after the deadline %+v", late)
	}
}

func TestPreflightStaleAnswers(t *testing.T) {
	now := time.Now()
	c := NewCandidate(0, asyncMode(), "ann", []Member{{"ing-a", "b1"}}, nil, now, time.Second)
	other := NewCandidate(0, asyncMode(), "ann", []Member{{"ing-a", "b1"}}, nil, now, time.Second)
	for name, a := range map[string]Answer{
		"an older candidate": {Candidate: other.ID, Hash: c.Hash, Instance: "ing-a", Boot: "b1", Result: PreflightOK},
		"an other hash":      {Candidate: c.ID, Hash: "x", Instance: "ing-a", Boot: "b1", Result: PreflightOK},
		"the boot before":    {Candidate: c.ID, Hash: c.Hash, Instance: "ing-a", Boot: "b1", Result: PreflightOK},
	} {
		current := map[string]string{}
		if name == "the boot before" {
			current["ing-a"] = "b2" // the ingestor restarted during the preflight
		}
		if got := Evaluate(c, []Answer{a}, current, now); got.Passed || got.Members[0].State != PreflightWaiting {
			t.Errorf("%s counts: %+v", name, got)
		}
	}
	// The new boot answers: it counts.
	a := Answer{Candidate: c.ID, Hash: c.Hash, Instance: "ing-a", Boot: "b2", Result: PreflightOK}
	if got := Evaluate(c, []Answer{a}, map[string]string{"ing-a": "b2"}, now); !got.Passed || !got.Done {
		t.Errorf("the new boot: %+v", got)
	}
	// An ingestor that joined after the candidate is not a member.
	if got := Evaluate(c, []Answer{a}, map[string]string{"ing-a": "b2", "ing-new": "b1"}, now); len(got.Members) != 1 {
		t.Errorf("a new ingestor is a member: %+v", got)
	}
	// No members: nothing to wait for.
	if got := Evaluate(Candidate{ID: "x"}, nil, nil, now); !got.Passed || !got.Done {
		t.Errorf("no members: %+v", got)
	}
}

func TestPreflightOpenAndCleanup(t *testing.T) {
	p, d := newPreflight(t)
	now := time.Now()
	old := NewCandidate(0, asyncMode(), "ann", []Member{{"ing-a", "b1"}}, nil, now.Add(-time.Minute), time.Second)
	cur := NewCandidate(0, asyncMode(), "ann", []Member{{"ing-a", "b1"}}, nil, now, 10*time.Second)
	for _, c := range []Candidate{old, cur} {
		if err := p.Create(t.Context(), c); err != nil {
			t.Fatal(err)
		}
	}
	open, err := p.Open(t.Context(), now)
	if err != nil || len(open) != 1 || open[0].ID != cur.ID {
		t.Fatalf("open %+v %v", open, err)
	}
	// A bad candidate (its hash does not match) gets an error answer.
	bad := cur
	bad.ID, bad.Hash = "0000000000000000001-bad", "nope"
	if err := p.Create(t.Context(), bad); err != nil {
		t.Fatal(err)
	}
	v := &Validator{
		Store: p, Desired: d, Instance: "ing-a", Boot: "b1",
		Check: func(config.DesiredSettings, config.DesiredSettings) (string, error) { return "", nil },
	}
	if err := v.Step(t.Context(), now); err != nil {
		t.Fatal(err)
	}
	as, _ := p.Answers(t.Context(), bad.ID)
	if len(as) != 1 || as[0].Result != PreflightError {
		t.Fatalf("bad candidate answers %+v", as)
	}
	if n, err := p.Cleanup(t.Context(), now.Add(2*PreflightKeep)); err != nil || n < 3 {
		t.Fatalf("cleanup %d %v", n, err)
	}
	if open, _ := p.Open(t.Context(), now); len(open) != 0 {
		t.Fatalf("after cleanup %+v", open)
	}
}

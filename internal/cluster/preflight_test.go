package cluster

import (
	"context"
	"errors"
	"fmt"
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
	members := []Member{{Instance: "ing-a", Boot: "b1"}, {Instance: "ing-b", Boot: "b1"}, {Instance: "ing-c", Boot: "b1"}}
	c := NewCandidate(0, asyncMode(), "ann", Membership{Members: members, Offline: []string{"ing-off"}}, now, 10*time.Second)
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
	c := NewCandidate(0, asyncMode(), "ann", Membership{Members: []Member{{Instance: "ing-a", Boot: "b1"}}}, now, time.Second)
	other := NewCandidate(0, asyncMode(), "ann", Membership{Members: []Member{{Instance: "ing-a", Boot: "b1"}}}, now, time.Second)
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
	old := NewCandidate(0, asyncMode(), "ann", Membership{Members: []Member{{Instance: "ing-a", Boot: "b1"}}}, now.Add(-time.Minute), time.Second)
	cur := NewCandidate(0, asyncMode(), "ann", Membership{Members: []Member{{Instance: "ing-a", Boot: "b1"}}}, now, 10*time.Second)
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

// A process that starts does not reject a candidate: it answers when it
// can check. The answered candidates do not collect in the memory.
func TestValidatorWhileStarting(t *testing.T) {
	p, d := newPreflight(t)
	now := time.Now()
	c := NewCandidate(0, asyncMode(), "ann", Membership{Members: []Member{{Instance: "ing-a", Boot: "b1"}}}, now, 10*time.Second)
	if err := p.Create(t.Context(), c); err != nil {
		t.Fatal(err)
	}
	starting := true
	v := &Validator{
		Store: p, Desired: d, Instance: "ing-a", Boot: "b1",
		Check: func(config.DesiredSettings, config.DesiredSettings) (string, error) {
			if starting {
				return "", ErrStarting
			}
			return "fp", nil
		},
	}
	if err := v.Step(t.Context(), now); !errors.Is(err, ErrStarting) {
		t.Fatalf("while it starts: %v", err)
	}
	if as, err := p.Answers(t.Context(), c.ID); err != nil || len(as) != 0 {
		t.Fatalf("answers %+v %v", as, err)
	}
	starting = false
	if err := v.Step(t.Context(), now); err != nil {
		t.Fatal(err)
	}
	if as, err := p.Answers(t.Context(), c.ID); err != nil || len(as) != 1 || as[0].Result != PreflightOK {
		t.Fatalf("answers %+v %v", as, err)
	}
	if err := v.Step(t.Context(), now.Add(time.Minute)); err != nil || len(v.done) != 0 {
		t.Errorf("after the deadline: %v %v", v.done, err)
	}
}

// Many answers of a newer candidate do not hide an older open one.
func TestOpenBehindManyAnswers(t *testing.T) {
	p, _ := newPreflight(t)
	now := time.Now()
	older := NewCandidate(0, asyncMode(), "ann", Membership{}, now, time.Minute)
	newer := NewCandidate(0, asyncMode(), "bob", Membership{}, now.Add(time.Second), time.Minute)
	for _, c := range []Candidate{older, newer} {
		if err := p.Create(t.Context(), c); err != nil {
			t.Fatal(err)
		}
	}
	for i := range preflightList + 20 {
		if err := p.Answer(t.Context(), Answer{Candidate: newer.ID, Instance: fmt.Sprintf("i%d", i), Boot: "b"}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := p.Open(t.Context(), now)
	if err != nil || len(got) != 2 || got[0].ID != newer.ID || got[1].ID != older.ID {
		t.Fatalf("open %+v %v", got, err)
	}
}

// An instance whose status Main cannot read is still a member; a damaged
// status of an old boot of a running instance is not.
func TestUnreadableStatusIsAMember(t *testing.T) {
	st := store(t)
	put := func(instance, boot, body string) {
		t.Helper()
		if _, err := st.Create(t.Context(), "status/v1/default/ingestor/"+instance+"/"+boot+".json", []byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	reg, err := registry.NewRegistry(st, "default")
	if err != nil {
		t.Fatal(err)
	}
	pub, err := registry.NewPublisher(st, registry.Status{
		Tenant: "default", Instance: "ing-a", Role: "ingestor", Boot: "b2", Started: time.Now(), Live: true,
		State: registry.StateReady,
	}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	pub.Update(registry.Status{Live: true, Ready: true, State: registry.StateReady})
	t.Cleanup(func() { _ = pub.Close(context.Background()) })
	put("ing-a", "b1", "{")
	put("ing-b", "b1", "{")
	put("ing-b", "b0", "{")

	v := NewView(reg, nil, nil, time.Hour)
	var members []Member
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end) && len(members) != 2; time.Sleep(10 * time.Millisecond) {
		s, err := v.Fresh(t.Context(), time.Now())
		if err != nil {
			t.Fatal(err)
		}
		members = MembersOf(s, registry.RoleIngestor).Members
		if a := MembersOf(s, registry.RoleAnalyzer).Members; len(a) != 0 {
			t.Fatalf("analyzers %+v", a)
		}
		if len(members) > 0 && members[0].Boot != "b2" {
			members = nil // the publisher did not write yet
		}
	}
	if len(members) != 2 || members[0].Error != "" || members[1].Instance != "ing-b" || members[1].Error == "" {
		t.Fatalf("members %+v", members)
	}
	c := NewCandidate(0, asyncMode(), "ann", Membership{Members: members[1:]}, time.Now(), time.Second)
	if p := Evaluate(c, nil, nil, time.Now().Add(time.Minute)); p.Passed || p.Members[0].State != PreflightTimedOut ||
		p.Members[0].Error == "" {
		t.Errorf("%+v", p)
	}
}

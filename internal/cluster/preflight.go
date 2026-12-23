package cluster

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/opstat"
	"github.com/eenchev/otel-swissknife/internal/registry"
)

// A preflight checks a candidate of the cluster-wide settings on each
// running instance before Main publishes it: each instance validates it
// on its own deployment config and code, without applying it, and writes
// an answer (docs/cluster.md#preflight). Main publishes only when all
// members said ok, or when an editor publishes anyway.

// The answers of a preflight.
const (
	PreflightOK       = "ok"        // the instance can apply it
	PreflightRejected = "rejected"  // the validation failed
	PreflightError    = "error"     // the instance could not validate it
	PreflightWaiting  = "waiting"   // no answer yet
	PreflightTimedOut = "timed_out" // no answer before the deadline
)

// PreflightKeep is how long the candidates and their answers stay.
const PreflightKeep = time.Hour

// preflightList is the most candidates that one read lists.
const preflightList = 100

// Member is an instance boot that must answer a preflight.
type Member struct {
	Instance string `json:"instance_id"`
	Boot     string `json:"boot_id"`
	// Error is why Main cannot read the status of the instance. It must
	// still answer.
	Error string `json:"error,omitempty"`
}

// Candidate is an immutable candidate of the cluster-wide settings.
type Candidate struct {
	ID          string                 `json:"id"`
	BaseVersion uint64                 `json:"base_version"`
	Hash        string                 `json:"hash"`
	Settings    config.DesiredSettings `json:"settings"`
	Actor       string                 `json:"actor"`
	Created     time.Time              `json:"created"`
	Deadline    time.Time              `json:"deadline"`
	// Members are the running instances when Main made the candidate;
	// Offline are the known instances that do not run; Disabled run, but
	// use only their config file (cluster.settings.enabled: false).
	Members  []Member `json:"members"`
	Offline  []string `json:"offline,omitempty"`
	Disabled []string `json:"disabled,omitempty"`
}

// Answer is the result of a preflight on one instance boot.
type Answer struct {
	Candidate  string `json:"candidate"`
	Hash       string `json:"hash"`
	Instance   string `json:"instance_id"`
	Boot       string `json:"boot_id"`
	AppVersion string `json:"app_version"`
	Result     string `json:"result"`
	Error      string `json:"error,omitempty"`
	// Fingerprint identifies the local config that the instance checked.
	Fingerprint string    `json:"fingerprint,omitempty"`
	Time        time.Time `json:"time"`
}

// MemberResult is the state of one member in a preflight.
type MemberResult struct {
	Instance    string `json:"instance_id"`
	Boot        string `json:"boot_id"`
	State       string `json:"state"`
	Error       string `json:"error,omitempty"`
	AppVersion  string `json:"app_version,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
}

// Preflight is a candidate with the state of each member.
type Preflight struct {
	ID      string         `json:"id"`
	Hash    string         `json:"hash"`
	Passed  bool           `json:"passed"`
	Done    bool           `json:"done"`
	Members []MemberResult `json:"members"`
	// Offline and Disabled are the instances that were not checked.
	Offline  []string `json:"offline,omitempty"`
	Disabled []string `json:"disabled,omitempty"`
}

// Failing is the members that did not say ok.
func (p Preflight) Failing() []string {
	var out []string
	for _, m := range p.Members {
		if m.State != PreflightOK {
			out = append(out, m.Instance+" ("+m.State+")")
		}
	}
	return out
}

// PreflightStore keeps the candidates of one role in
// desired/v1/<tenant>/preflight/<role>/.
type PreflightStore struct {
	st     objstore.Store
	prefix string
}

// NewPreflightStore opens the preflights of a role (ingestor or analyzer).
func NewPreflightStore(st objstore.Store, tenant, role string) (*PreflightStore, error) {
	if err := objstore.CheckPart("tenant", tenant); err != nil {
		return nil, err
	}
	if err := objstore.CheckPart("role", role); err != nil {
		return nil, err
	}
	return &PreflightStore{st: st, prefix: "desired/v1/" + tenant + "/preflight/" + role + "/"}, nil
}

// HashSettings is the content hash of settings.
func HashSettings(s config.DesiredSettings) string {
	b, err := json.Marshal(s)
	if err != nil {
		return "" // not a valid candidate: no answer matches it
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// candidateKey sorts the candidates newest first.
func (p *PreflightStore) candidateKey(id string) string { return p.prefix + id + ".json" }

func (p *PreflightStore) answerKey(id, instance, boot string) string {
	return p.prefix + id + "/" + instance + "." + boot + ".json"
}

// NewCandidate makes a candidate with a new id.
func NewCandidate(base uint64, s config.DesiredSettings, actor string, m Membership,
	now time.Time, timeout time.Duration,
) Candidate {
	var r [4]byte
	_, _ = rand.Read(r[:])
	return Candidate{
		ID:          fmt.Sprintf("%019d-%s", math.MaxInt64-now.UnixNano(), hex.EncodeToString(r[:])),
		BaseVersion: base, Hash: HashSettings(s),
		Settings: s, Actor: actor, Created: now, Deadline: now.Add(timeout), Members: m.Members, Offline: m.Offline,
		Disabled: m.Disabled,
	}
}

// Create writes a candidate; it never changes after that.
func (p *PreflightStore) Create(ctx context.Context, c Candidate) error {
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	_, err = p.st.Create(ctx, p.candidateKey(c.ID), b)
	return err
}

// Get reads a candidate.
func (p *PreflightStore) Get(ctx context.Context, id string) (Candidate, error) {
	if objstore.CheckPart("candidate", id) != nil {
		return Candidate{}, objstore.ErrNotFound
	}
	var c Candidate
	b, _, err := p.st.Get(ctx, p.candidateKey(id), desiredMaxBytes)
	if err == nil {
		err = json.Unmarshal(b, &c)
	}
	return c, err
}

// Open returns the candidates whose deadline is after now, newest first.
func (p *PreflightStore) Open(ctx context.Context, now time.Time) ([]Candidate, error) {
	var out []Candidate
	after := ""
	for {
		objs, err := p.st.List(ctx, p.prefix, after, preflightList)
		if err != nil {
			return nil, err
		}
		id := ""
		for _, o := range objs {
			name := strings.TrimPrefix(o.Key, p.prefix)
			if strings.Contains(name, "/") || !strings.HasSuffix(name, ".json") {
				continue
			}
			id = strings.TrimSuffix(name, ".json")
			c, err := p.Get(ctx, id)
			if err != nil {
				continue
			}
			if c.Deadline.Before(now) {
				return out, nil // the next ones are older
			}
			out = append(out, c)
		}
		if len(objs) < preflightList || id == "" {
			return out, nil
		}
		after = p.prefix + id + "0" // after "<id>/": the answers can fill the page
	}
}

// Answer writes the answer of an instance boot; the first one stays.
func (p *PreflightStore) Answer(ctx context.Context, a Answer) error {
	b, err := json.Marshal(a)
	if err != nil {
		return err
	}
	_, err = p.st.Create(ctx, p.answerKey(a.Candidate, a.Instance, a.Boot), b)
	if errors.Is(err, objstore.ErrExists) {
		return nil
	}
	return err
}

// Answers reads the answers of a candidate.
func (p *PreflightStore) Answers(ctx context.Context, id string) ([]Answer, error) {
	objs, err := objstore.ListAll(ctx, p.st, p.prefix+id+"/")
	if err != nil {
		return nil, err
	}
	out := make([]Answer, 0, len(objs))
	for _, o := range objs {
		b, _, err := p.st.Get(ctx, o.Key, desiredMaxBytes)
		if err != nil {
			return nil, err
		}
		var a Answer
		if json.Unmarshal(b, &a) == nil {
			out = append(out, a)
		}
	}
	return out, nil
}

// Cleanup removes the candidates and answers older than PreflightKeep
// (Main only).
func (p *PreflightStore) Cleanup(ctx context.Context, now time.Time) (int, error) {
	objs, err := objstore.ListAll(ctx, p.st, p.prefix)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, o := range objs {
		if now.Sub(o.Modified) <= PreflightKeep {
			continue
		}
		if err := p.st.Delete(ctx, o.Key); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// Evaluate gives the state of each member: an answer counts only for the
// same candidate, hash and the current boot of the instance (current
// maps an instance to the boot that runs now; a member that is not in it
// keeps its boot of the candidate).
func Evaluate(c Candidate, answers []Answer, current map[string]string, now time.Time) Preflight {
	p := Preflight{ID: c.ID, Hash: c.Hash, Offline: c.Offline, Disabled: c.Disabled, Passed: true, Done: true}
	late := now.After(c.Deadline)
	for _, m := range c.Members {
		boot := m.Boot
		if b, ok := current[m.Instance]; ok {
			boot = b
		}
		r := MemberResult{Instance: m.Instance, Boot: boot, State: PreflightWaiting, Error: m.Error}
		i := slices.IndexFunc(answers, func(a Answer) bool {
			return a.Candidate == c.ID && a.Hash == c.Hash && a.Instance == m.Instance && a.Boot == boot
		})
		if i >= 0 {
			a := answers[i]
			r.State, r.Error, r.AppVersion, r.Fingerprint = a.Result, a.Error, a.AppVersion, a.Fingerprint
		} else if late {
			r.State = PreflightTimedOut
		}
		if r.State == PreflightWaiting {
			p.Done = false
		}
		if r.State != PreflightOK {
			p.Passed = false
		}
		p.Members = append(p.Members, r)
	}
	return p
}

// ErrStarting is a CheckFunc that cannot check yet: the validator gives
// no answer, and tries again at its next step.
var ErrStarting = errors.New("the process is starting")

// CheckFunc validates settings on the local config without applying
// them; it returns a fingerprint of the local config.
type CheckFunc func(cluster, instance config.DesiredSettings) (string, error)

// Validator answers the preflights in an instance.
type Validator struct {
	Store      *PreflightStore
	Desired    *DesiredStore
	Instance   string
	Boot       string
	AppVersion string
	Check      CheckFunc

	done map[string]bool
}

// Step answers the open candidates that name this instance. A storage
// error stops the step; the next step tries again.
func (v *Validator) Step(ctx context.Context, now time.Time) error {
	if v.done == nil {
		v.done = map[string]bool{}
	}
	cands, err := v.Store.Open(ctx, now)
	if err != nil {
		return err
	}
	maps.DeleteFunc(v.done, func(id string, _ bool) bool {
		return !slices.ContainsFunc(cands, func(c Candidate) bool { return c.ID == id })
	})
	for _, c := range cands {
		if v.done[c.ID] || !slices.ContainsFunc(c.Members, func(m Member) bool { return m.Instance == v.Instance }) {
			continue
		}
		start := time.Now()
		a, err := v.answer(ctx, c, now)
		if err != nil {
			return err
		}
		if err := v.Store.Answer(ctx, a); err != nil {
			return err
		}
		v.done[c.ID] = true
		opstat.Preflights.Observe(time.Since(start), a.Result)
		slog.InfoContext(ctx, "preflight answered", "candidate", c.ID, "result", a.Result)
	}
	return nil
}

func (v *Validator) answer(ctx context.Context, c Candidate, now time.Time) (Answer, error) {
	a := Answer{
		Candidate: c.ID, Hash: c.Hash, Instance: v.Instance, Boot: v.Boot, AppVersion: v.AppVersion,
		Result: PreflightOK, Time: now,
	}
	if HashSettings(c.Settings) != c.Hash {
		a.Result, a.Error = PreflightError, "the hash of the candidate does not match its settings"
		return a, nil
	}
	own, _, err := v.Desired.Read(ctx, v.Instance)
	if err != nil {
		a.Result, a.Error = PreflightError, "read the overrides: "+err.Error()
		return a, nil //nolint:nilerr // the error is in the answer
	}
	fp, err := v.Check(c.Settings, own.Settings)
	if errors.Is(err, ErrStarting) {
		return a, err
	}
	a.Fingerprint = fp
	if err != nil {
		a.Result, a.Error = PreflightRejected, err.Error()
	}
	return a, nil
}

// Run answers the preflights each poll until ctx ends.
func (v *Validator) Run(ctx context.Context, poll time.Duration) {
	t := time.NewTicker(poll)
	defer t.Stop()
	for {
		err := opstat.Task(ctx, "preflight", func() error { return v.Step(ctx, time.Now()) })
		if err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "preflight", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Membership is the instances of a role at one time.
type Membership struct {
	Members  []Member
	Offline  []string
	Disabled []string
	// Current is the boot of each member.
	Current map[string]string
}

// MembersOf returns the members of a preflight of role in snap: the
// running instances that apply the settings of Main (the newest boot of
// each). An instance whose status Main cannot read is also a member,
// unless an other boot of it runs: it can be a running one.
func MembersOf(snap *Snapshot, role string) Membership {
	m := Membership{Current: map[string]string{}}
	readable := map[string]bool{} // running
	for _, in := range snap.Instances {
		switch {
		case in.Role != role || in.Older:
		case in.Health == registry.HealthOffline || in.State == registry.StateStopped:
			m.Offline = append(m.Offline, in.Instance)
		case settingsDisabled(in.Details):
			readable[in.Instance] = true
			m.Disabled = append(m.Disabled, in.Instance)
		default:
			readable[in.Instance] = true
			m.add(Member{Instance: in.Instance, Boot: in.Boot})
		}
	}
	for _, u := range snap.Unreadable {
		if u.Role == role && !readable[u.Instance] {
			readable[u.Instance] = true
			m.add(Member{Instance: u.Instance, Boot: u.Boot, Error: "status: " + capText(u.Error())})
		}
	}
	return m
}

func (m *Membership) add(x Member) {
	m.Members = append(m.Members, x)
	m.Current[x.Instance] = x.Boot
}

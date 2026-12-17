package compose

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/forwarder"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/otlpgrpc"
	"github.com/eenchev/otel-swissknife/internal/otlpjson"
	"github.com/eenchev/otel-swissknife/internal/pipeline"
)

// Target is where a composed request goes: a configured destination by
// name. Endpoints that are not in the config file are not allowed.
type Target struct {
	Destination string `json:"destination,omitempty"`
}

// SendRequest asks to send an OTLP/JSON request.
type SendRequest struct {
	Signal model.Signal `json:"signal"`
	// OTLP is the request as OTLP/JSON; placeholders like {{now}} are
	// resolved for every send.
	OTLP   string `json:"otlp"`
	Edits  Edits  `json:"edits"`
	Target Target `json:"target"`
	// Route "direct" sends only to the target; "proxy" puts the request
	// through the normal pipeline (counted, captured, fanned out to every
	// destination) and Target is ignored.
	Route  string `json:"route"`
	Repeat int    `json:"repeat"`
	// Origin is "composer" or "resend" (for display).
	Origin string `json:"origin"`
}

// Attempt is one send of the request.
type Attempt struct {
	Seq          int     `json:"seq"`
	Destination  string  `json:"destination"`
	State        string  `json:"state"`
	Code         string  `json:"code,omitempty"`
	Error        string  `json:"error,omitempty"`
	Rejected     int64   `json:"rejected,omitempty"`
	PartialMsg   string  `json:"partial_message,omitempty"`
	LatencyMs    float64 `json:"latency_ms"`
	ResponseBody string  `json:"response_body,omitempty"`
	RequestID    uint64  `json:"request_id,omitempty"` // proxy route: the request record
}

// Result describes one send operation.
type Result struct {
	ID       uint64            `json:"id"`
	At       time.Time         `json:"at"`
	Origin   string            `json:"origin"`
	Signal   model.Signal      `json:"signal"`
	Route    string            `json:"route"`
	Target   string            `json:"target"`
	Protocol string            `json:"protocol,omitempty"`
	URL      string            `json:"url,omitempty"`
	Items    int               `json:"items"`
	Bytes    int               `json:"bytes"`
	Headers  map[string]string `json:"headers,omitempty"`
	Attempts []Attempt         `json:"attempts"`
	// Body is the first request actually sent, as OTLP/JSON.
	Body string `json:"body"`
	// Reproduce is a curl or grpcurl command line for the same request.
	Reproduce string `json:"reproduce,omitempty"`
}

// Sender sends composed requests and remembers the last results.
type Sender struct {
	P *pipeline.Pipeline

	mu      sync.Mutex
	results []*Result
	nextID  atomic.Uint64
}

const keepResults = 100

// Results returns recent results, newest first.
func (s *Sender) Results() []*Result {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*Result, len(s.results))
	for i, r := range s.results {
		out[len(s.results)-1-i] = r
	}
	return out
}

// Send validates and sends a request, Repeat times.
func (s *Sender) Send(ctx context.Context, req SendRequest) (*Result, error) {
	if err := req.normalize(); err != nil {
		return nil, err
	}
	res := &Result{ID: s.nextID.Add(1), At: time.Now(), Origin: req.Origin, Signal: req.Signal, Route: req.Route}
	dest, err := s.target(req)
	if err != nil {
		return nil, err
	}
	res.Target, res.Protocol = dest.Name, dest.Protocol
	if req.Route == routeProxy {
		res.Target = "proxy pipeline"
	}
	marker := map[string][]string{MarkerHeader: {strconv.FormatUint(res.ID, 10)}}
	for i := 1; i <= req.Repeat && ctx.Err() == nil; i++ {
		msg, raw, err := build(req, i)
		if err != nil {
			return nil, err
		}
		if i == 1 {
			body, _ := otlpjson.Marshal(msg)
			res.Body, res.Bytes, res.Items = string(body), len(raw), model.CountItems(msg)
			if req.Route == "direct" {
				res.URL, res.Headers, res.Reproduce = describe(dest, req.Signal, msg, marker)
			}
		}
		var a Attempt
		if req.Route == routeProxy {
			a = s.viaProxy(ctx, req.Signal, msg, raw, marker)
		} else {
			a = attempt(forwarder.SendOnce(ctx, dest, &forwarder.Payload{
				Signal: req.Signal, Msg: msg, Raw: raw, Headers: marker,
				Items: res.Items, Request: flow.NewRequest(req.Signal, "composer", "", "", len(raw), res.Items),
			}))
		}
		a.Seq = i
		res.Attempts = append(res.Attempts, a)
	}
	s.mu.Lock()
	s.results = append(s.results, res)
	if len(s.results) > keepResults {
		s.results = s.results[len(s.results)-keepResults:]
	}
	s.mu.Unlock()
	return res, nil
}

func (req *SendRequest) normalize() error {
	if _, err := model.ParseSignal(string(req.Signal)); err != nil {
		return err
	}
	if req.Repeat <= 0 {
		req.Repeat = 1
	}
	if req.Repeat > 100 {
		return errors.New("repeat must be at most 100 (for more, use the load generator)")
	}
	if req.Origin == "" {
		req.Origin = "composer"
	}
	if req.Route == "" {
		req.Route = "direct"
	}
	if req.Route != "direct" && req.Route != routeProxy {
		return errors.New(`route must be "direct" or "proxy"`)
	}
	return nil
}

// target resolves where a direct send goes; a proxy send has none.
func (s *Sender) target(req SendRequest) (config.Destination, error) {
	if req.Route == routeProxy {
		return config.Destination{}, nil
	}
	return ResolveTarget(s.P, req.Target)
}

// ResolveTarget returns the config of a configured destination by name.
func ResolveTarget(p *pipeline.Pipeline, t Target) (config.Destination, error) {
	if t.Destination == "" {
		return config.Destination{}, errors.New("target: give the name of a configured destination")
	}
	d, ok := p.Forward.Config(t.Destination)
	if !ok {
		return d, fmt.Errorf("unknown destination %q", t.Destination)
	}
	return d, nil
}

// build resolves the placeholders for send number i and applies the edits.
func build(req SendRequest, i int) (msg proto.Message, raw []byte, err error) {
	text, err := Resolve(req.OTLP, i, time.Now())
	if err != nil {
		return nil, nil, err
	}
	msg = model.NewRequest(req.Signal)
	if err := otlpjson.Unmarshal([]byte(text), msg); err != nil {
		return nil, nil, fmt.Errorf("request is not valid OTLP/JSON for %s: %w", req.Signal, err)
	}
	Apply(msg, req.Edits)
	raw, err = proto.Marshal(msg)
	return msg, raw, err
}

func attempt(o forwarder.Outcome) Attempt {
	a := Attempt{
		Destination: o.Destination, State: o.State, Code: o.Code, Error: o.Error,
		Rejected: o.Rejected, LatencyMs: o.LatencyMs,
	}
	if o.State == flow.StatePartial {
		a.PartialMsg = o.ErrorMessage
	}
	if len(o.Body) > 0 && !strings.Contains(o.ContentType, "protobuf") {
		a.ResponseBody = truncate(string(o.Body), 4000)
	}
	return a
}

// viaProxy puts the request through the pipeline like received traffic
// and waits (up to 30 s) for every destination to answer.
func (s *Sender) viaProxy(
	ctx context.Context, sig model.Signal, msg proto.Message, raw []byte, headers map[string][]string,
) Attempt {
	t0 := time.Now()
	req, reply := s.P.Handle(sig, msg, raw, pipeline.Meta{
		Transport: "composer", Peer: "composer", UserAgent: "otel-swissknife composer",
		Headers: headers, Size: len(raw),
	})
	if reply != nil {
		select {
		case <-reply:
		case <-ctx.Done():
		}
	}
	deadline := time.Now().Add(30 * time.Second)
	for req.Overall() == flow.StatePending && time.Now().Before(deadline) && ctx.Err() == nil {
		time.Sleep(50 * time.Millisecond)
	}
	a := Attempt{
		Destination: "all destinations", State: req.Overall(), RequestID: req.ID,
		LatencyMs: float64(time.Since(t0).Microseconds()) / 1000,
	}
	var errs []string
	for _, r := range req.Results() {
		if r.Error != "" {
			errs = append(errs, r.Destination+": "+r.Error)
		}
		a.Rejected += r.Rejected
	}
	a.Error = strings.Join(errs, "; ")
	return a
}

// describe returns the URL, the headers sent (secrets redacted) and a
// command line that reproduces the request.
func describe(
	d config.Destination, sig model.Signal, msg proto.Message, marker map[string][]string,
) (addr string, sent map[string]string, command string) {
	if d.Type == config.TypeBlackhole {
		return "black hole (nothing is sent)", map[string]string{}, ""
	}
	h := map[string][]string{}
	for k, v := range d.Headers {
		h[strings.ToLower(k)] = []string{v}
	}
	for k, v := range marker {
		h[k] = v
	}
	shown := flow.Redact(h)
	keys := make([]string, 0, len(shown))
	for k := range shown {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if d.Type == config.TypeArrow { // no command line speaks OTel Arrow
		return d.Endpoint, shown, ""
	}
	if d.Protocol == "grpc" {
		target := d.Endpoint
		if u, err := url.Parse(target); err == nil && u.Host != "" {
			target = u.Host
		}
		var b strings.Builder
		b.WriteString("grpcurl")
		if d.TLS.Insecure {
			b.WriteString(" -plaintext")
		}
		for _, k := range keys {
			fmt.Fprintf(&b, " -H '%s: %s'", k, shown[k])
		}
		body, _ := protojson.Marshal(msg) // grpcurl wants base64 ids
		fmt.Fprintf(&b, " -d '%s' %s %s", strings.ReplaceAll(string(body), "'", `'\''`), target,
			strings.TrimPrefix(otlpgrpc.Method(sig), "/"))
		return target, shown, b.String()
	}
	u := d.Endpoint
	if !strings.Contains(u, "://") {
		if d.TLS.Insecure {
			u = "http://" + u
		} else {
			u = "https://" + u
		}
	}
	if !strings.HasSuffix(strings.TrimSuffix(u, "/"), "/v1/"+string(sig)) {
		u = strings.TrimSuffix(u, "/") + "/v1/" + string(sig)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "curl -sS -X POST '%s' -H 'Content-Type: application/json'", u)
	for _, k := range keys {
		fmt.Fprintf(&b, " -H '%s: %s'", k, shown[k])
	}
	body, _ := otlpjson.Marshal(msg)
	fmt.Fprintf(&b, " --data-binary '%s'", strings.ReplaceAll(string(body), "'", `'\''`))
	return u, shown, b.String()
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// routeProxy sends a composed request through the proxy pipeline.
const routeProxy = "proxy"

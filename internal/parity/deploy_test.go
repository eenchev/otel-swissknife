package parity

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/protobuf/proto"
)

// binary builds the real program once for all tests.
var binary = sync.OnceValues(func() (string, error) {
	if bin := os.Getenv("OSK_PERF_BIN"); bin != "" { // measure an other version
		return bin, nil
	}
	dir, err := os.MkdirTemp("", "parity")
	if err != nil {
		return "", err
	}
	bin := filepath.Join(dir, "otel-swissknife")
	out, err := exec.CommandContext(context.Background(), "go", "build", "-o", bin, "../../cmd/otel-swissknife").CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("go build: %w: %s", err, out)
	}
	return bin, nil
})

func TestMain(m *testing.M) {
	if job := os.Getenv(driveEnv); job != "" { // the clients of TestPerformance
		if err := driveProcess(job); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	code := m.Run()
	if bin, err := binary(); err == nil && bin != os.Getenv("OSK_PERF_BIN") {
		_ = os.RemoveAll(filepath.Dir(bin))
	}
	os.Exit(code)
}

// deployment is a running product, as a user reaches it.
type deployment struct {
	t *testing.T
	// api is the URL of the standalone process or of Main.
	api string
	// otlp is the URL of an OTLP/HTTP receiver.
	otlp string
	// opamp is the address of the OpAMP server.
	opamp   string
	backend *backend
	procs   map[string]*process
}

// The parts of a deployment that a scenario can restart.
const (
	partAPI      = "api"
	partData     = "data"
	partAnalysis = "analysis"
)

type process struct {
	args []string
	cmd  *exec.Cmd
	log  *bytes.Buffer
	url  string // answers when the process is up
}

// nextPort is the next port that freeAddr tries. The ports are below the ones
// that the system gives to connections and to listeners on port 0: a port
// stays free until the process that gets it starts.
var nextPort atomic.Int32

const firstPort, lastPort = 20000, 29999

// freeAddr returns a local address, each one only once.
func freeAddr(t *testing.T) string {
	t.Helper()
	for {
		port := firstPort + nextPort.Add(1)
		if port > lastPort {
			t.Fatal("no free port")
		}
		addr := fmt.Sprintf("127.0.0.1:%d", port)
		l, err := new(net.ListenConfig).Listen(t.Context(), "tcp", addr)
		if err != nil {
			continue
		}
		_ = l.Close()
		return addr
	}
}

// pipelineConfig is the part of the config that both deployments share.
const pipelineConfig = `
receivers:
  grpc: {enabled: false}
  http: {listen: %q}
destinations:
  - {name: backend, endpoint: %q, protocol: http/protobuf, primary: true, retry: {enabled: false}}
`

// mainConfig is the part of the config that Main has.
const mainConfig = `
opamp: {server: {listen: %q}}
captures:
  - {id: all, name: all, signal: traces, persist: true}
contracts: {registries: [%q]}
`

// registry is the folder with the semantic conventions of the deployments.
func registry(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs("../../examples/contracts/registry")
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// newStandalone starts one standalone process.
func newStandalone(t *testing.T) *deployment {
	t.Helper()
	d := &deployment{t: t, backend: newBackend(t), procs: map[string]*process{}}
	ui, otlp := freeAddr(t), freeAddr(t)
	d.opamp = freeAddr(t)
	d.api, d.otlp = "http://"+ui, "http://"+otlp
	p := d.run("standalone", d.api, fmt.Sprintf("ui: {listen: %q}\nstorage: {type: file, data_dir: %q, save_interval: 200ms}\n",
		ui, t.TempDir())+fmt.Sprintf(pipelineConfig, otlp, d.backend.url)+fmt.Sprintf(mainConfig, d.opamp, registry(t)))
	d.procs[partAPI], d.procs[partData], d.procs[partAnalysis] = p, p, p
	return d
}

// newCluster starts Main, two ingestors and an analyzer on one folder.
func newCluster(t *testing.T) *deployment {
	t.Helper()
	return newClusterOf(t, 1)
}

// newClusterOf is newCluster with more analyzers: an-1, an-2 and so on.
func newClusterOf(t *testing.T, analyzers int) *deployment {
	t.Helper()
	d := &deployment{t: t, backend: newBackend(t), procs: map[string]*process{}}
	kafka := kafkaLog(t, 2)
	role := func(name string) string {
		return kafka + fmt.Sprintf(`
role: %s
shared_storage: {type: file, dir: %q, partitions: 2}
cluster: {status_interval: 1s, settle_time: 1s, commands: {poll_interval: 100ms},
  settings: {editors: [anonymous], traffic_editors: [anonymous]}}
`, name, filepath.Join(d.shared(), "store"))
	}
	headless := func(kind, id, more string) *process {
		ops := freeAddr(t)
		return d.run(id, "http://"+ops, role(kind)+fmt.Sprintf(
			"storage: {data_dir: %q}\ninstance_id: %s\ntelemetry: {metrics: {prometheus: {listen: %q}}}\n",
			t.TempDir(), id, ops)+more)
	}
	otlp, ui := freeAddr(t), freeAddr(t)
	d.opamp = freeAddr(t)
	d.api, d.otlp = "http://"+ui, "http://"+otlp
	d.procs[partData] = headless("ingestor", "ing-1", fmt.Sprintf(pipelineConfig, otlp, d.backend.url))
	headless("ingestor", "ing-2", fmt.Sprintf(pipelineConfig, freeAddr(t), d.backend.url))
	d.procs[partAPI] = d.run("main", d.api, role("main")+
		fmt.Sprintf("ui: {listen: %q}\ninstance_id: main-1\nstorage: {data_dir: %q}\n", ui, t.TempDir())+fmt.Sprintf(mainConfig, d.opamp, registry(t)))
	const analyzer = "analyzer: {checkpoint_interval: 200ms, poll_interval: 100ms}\n"
	d.procs[partAnalysis] = headless("analyzer", "an-1", analyzer)
	for i := 2; i <= analyzers; i++ {
		headless("analyzer", fmt.Sprintf("an-%d", i), analyzer)
	}
	d.wait("the cluster to be complete", func() bool {
		var in struct {
			Instances []struct {
				Role    string         `json:"role"`
				Health  string         `json:"health"`
				Details map[string]any `json:"details"`
			} `json:"instances"`
		}
		d.get("/cluster/instances?current=true", &in)
		up := map[string]int{}
		for _, i := range in.Instances {
			if i.Health == "up" && len(i.Details) > 0 {
				up[i.Role]++
			}
		}
		var ps struct {
			Partitions []struct {
				Holder string `json:"holder"`
			} `json:"partitions"`
		}
		d.get("/cluster/partitions", &ps)
		return up["ingestor"] == 2 && up["analyzer"] == analyzers && len(ps.Partitions) == 2 &&
			ps.Partitions[0].Holder != "" && ps.Partitions[1].Holder != "" && d.code(http.MethodGet, "/processors", nil) == 200
	})
	return d
}

var dirs sync.Map

// shared is the folder of the deployment for the shared storage, the same
// for each call.
func (d *deployment) shared() string {
	v, ok := dirs.Load(d)
	if !ok {
		v, _ = dirs.LoadOrStore(d, d.t.TempDir())
	}
	return filepath.Join(v.(string), "shared")
}

func (d *deployment) run(name, url, config string) *process {
	d.t.Helper()
	bin, err := binary()
	if err != nil {
		d.t.Fatal(err)
	}
	file := filepath.Join(d.t.TempDir(), name+".yaml")
	if err := os.WriteFile(file, []byte(config), 0o600); err != nil {
		d.t.Fatal(err)
	}
	p := &process{args: append(onCPU(name), bin, "--config", file), log: &bytes.Buffer{}, url: url}
	d.start(p)
	d.t.Cleanup(func() {
		p.stop()
		if d.t.Failed() {
			d.t.Logf("warnings of %s:\n%s", name, warnings(p.log.String()))
		}
	})
	return p
}

// warnings are the log lines that are not at the info level.
func warnings(log string) string {
	var b strings.Builder
	for l := range strings.Lines(log) {
		if !strings.Contains(l, "level=INFO") {
			b.WriteString(l)
		}
	}
	return b.String()
}

func (d *deployment) start(p *process) {
	d.t.Helper()
	// Not the context of the test: the cleanup stops it with SIGTERM.
	p.cmd = exec.CommandContext(context.Background(), p.args[0], p.args[1:]...)
	p.cmd.Stdout, p.cmd.Stderr = p.log, p.log
	if err := p.cmd.Start(); err != nil {
		d.t.Fatal(err)
	}
	d.wait("a process to start", func() bool {
		code, _ := request(d.t, http.MethodGet, p.url+"/readyz", nil)
		return code == http.StatusOK
	})
}

func (p *process) stop() {
	_ = p.cmd.Process.Signal(syscall.SIGTERM)
	_ = p.cmd.Wait()
}

// restart stops a part cleanly and starts it again.
func (d *deployment) restart(part string) {
	d.t.Helper()
	p := d.procs[part]
	p.stop()
	d.start(p)
}

const waitFor = 30 * time.Second

// wait polls cond until it is true.
func (d *deployment) wait(what string, cond func() bool) {
	d.t.Helper()
	if !poll(waitFor, cond) {
		d.t.Fatalf("timed out: wait for %s", what)
	}
}

// poll waits at most limit for cond, and tells whether it became true. A
// scenario uses it for an effect that a deployment may not have.
func poll(limit time.Duration, cond func() bool) bool {
	for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if cond() {
			return true
		}
	}
	return false
}

func request(t *testing.T, method, url string, body any) (code int, answer []byte) {
	t.Helper()
	var rd io.Reader = http.NoBody
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(t.Context(), method, url, rd)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, nil // not up yet
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, out
}

// call sends a request to the API: path is without /api/v1.
func (d *deployment) call(method, path string, body any) (code int, answer []byte) {
	d.t.Helper()
	return request(d.t, method, d.api+"/api/v1"+path, body)
}

func (d *deployment) code(method, path string, body any) int {
	d.t.Helper()
	code, _ := d.call(method, path, body)
	return code
}

// get reads JSON into v; v keeps its value on an error.
func (d *deployment) get(path string, v any) {
	d.t.Helper()
	if code, out := d.call(http.MethodGet, path, nil); code == http.StatusOK {
		_ = json.Unmarshal(out, v)
	}
}

// send exports traces to the receiver, and returns the HTTP code.
func (d *deployment) send(req *coltracepb.ExportTraceServiceRequest) int {
	d.t.Helper()
	return d.export("/v1/traces", req)
}

// export sends an OTLP request to a path of the receiver.
func (d *deployment) export(path string, req proto.Message) int {
	d.t.Helper()
	b, err := proto.Marshal(req)
	if err != nil {
		d.t.Fatal(err)
	}
	r, err := http.NewRequestWithContext(d.t.Context(), http.MethodPost, d.otlp+path, bytes.NewReader(b))
	if err != nil {
		d.t.Fatal(err)
	}
	r.Header.Set("Content-Type", "application/x-protobuf")
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		d.t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

// backend is a fake OTLP/HTTP backend: it keeps what arrives.
type backend struct {
	url  string
	mu   sync.Mutex
	got  []*coltracepb.ExportTraceServiceRequest
	code int
}

func newBackend(t *testing.T) *backend {
	t.Helper()
	b := &backend{code: http.StatusOK}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		msg := &coltracepb.ExportTraceServiceRequest{}
		b.mu.Lock()
		defer b.mu.Unlock()
		if strings.HasSuffix(r.URL.Path, "/v1/traces") && proto.Unmarshal(raw, msg) == nil {
			b.got = append(b.got, msg)
		}
		w.Header().Set("Content-Type", "application/x-protobuf")
		w.WriteHeader(b.code)
	}))
	b.url = srv.URL
	t.Cleanup(srv.Close)
	return b
}

// answer sets the HTTP code of the next answers.
func (b *backend) answer(code int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.code = code
}

// spans are the spans that arrived, as name and string attributes.
func (b *backend) spans() []span {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []span
	for _, m := range b.got {
		for _, rs := range m.GetResourceSpans() {
			for _, ss := range rs.GetScopeSpans() {
				for _, s := range ss.GetSpans() {
					x := span{Name: s.GetName(), Attrs: map[string]string{}}
					for _, kv := range s.GetAttributes() {
						x.Attrs[kv.GetKey()] = kv.GetValue().GetStringValue()
					}
					out = append(out, x)
				}
			}
		}
	}
	return out
}

// named is the first span with the name that arrived.
func (b *backend) named(name string) (span, bool) {
	for _, s := range b.spans() {
		if s.Name == name {
			return s, true
		}
	}
	return span{}, false
}

type span struct {
	Name  string
	Attrs map[string]string
}

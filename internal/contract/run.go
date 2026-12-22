package contract

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"strings"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/emptypb"

	"github.com/eenchev/otel-swissknife/internal/compression" // also adds gzip, zstd and snappy to gRPC
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/otlpgrpc"
	"github.com/eenchev/otel-swissknife/internal/otlpjson"
)

// The protocols of `contract run`, as OTEL_EXPORTER_OTLP_PROTOCOL names them.
const (
	ProtoHTTP = "http/protobuf"
	ProtoJSON = "http/json"
	ProtoGRPC = "grpc"
)

// runSource names the items of `contract run` in violations.
const runSource = cmdRun

type runFlags struct {
	protocol string
	drain    time.Duration
	duration time.Duration
}

func (r *runFlags) flags(fs *flag.FlagSet) {
	fs.StringVar(&r.protocol, "protocol", ProtoHTTP,
		"OTEL_EXPORTER_OTLP_PROTOCOL for COMMAND: http/protobuf, http/json or grpc")
	fs.DurationVar(&r.drain, "drain", time.Second, "time to wait for late exports after COMMAND stops")
	fs.DurationVar(&r.duration, "duration", 0, "stop COMMAND after this time (0: wait until it stops)")
}

// mainRun runs `contract run`.
func mainRun(f cliFlags, cmd []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if err := f.validate(); err != nil {
		fmt.Fprintln(stderr, "contract:", err)
		return ExitUsage
	}
	if !slices.Contains([]string{ProtoHTTP, ProtoJSON, ProtoGRPC}, f.run.protocol) {
		fmt.Fprintf(stderr, "contract: -protocol must be %s, %s or %s, not %q\n",
			ProtoHTTP, ProtoJSON, ProtoGRPC, f.run.protocol)
		return ExitUsage
	}
	if len(cmd) == 0 {
		fmt.Fprintln(stderr, "contract: give the COMMAND to run after --")
		return ExitUsage
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	items, cmdErr, err := runCommand(ctx, f.run, cmd, stdin, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "contract:", err)
		return ExitUsage
	}
	results, err := checkAll(f, items)
	code := finish(f, results, err, stdout, stderr)
	if cmdErr != nil && code == ExitPass {
		fmt.Fprintln(stderr, "contract: the command failed:", cmdErr)
		return ExitFail
	}
	return code
}

// runCommand starts the receiver, runs the command and gives the items
// that it sent. cmdErr is the error of the command itself.
func runCommand(ctx context.Context, rf runFlags, args []string, stdin io.Reader,
	output io.Writer,
) (items []Item, cmdErr, err error) {
	sink := &sink{}
	endpoint, closeAll, err := sink.listen(ctx, rf.protocol)
	if err != nil {
		return nil, nil, err
	}
	defer closeAll()
	if rf.duration > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, rf.duration)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, args[0], args[1:]...) //nolint:gosec // the command that the user gave
	cmd.Env = childEnv(os.Environ(), endpoint, rf.protocol)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, output, output
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Start(); err != nil {
		return nil, nil, fmt.Errorf("start %s: %w", args[0], err)
	}
	cmdErr = cmd.Wait()
	if rf.duration > 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		cmdErr = nil // stopped by -duration
	}
	time.Sleep(rf.drain)
	if bad := sink.failure(); bad != "" {
		fmt.Fprintln(output, "contract: the receiver refused a request:", bad)
	}
	return sink.collected(), cmdErr, nil
}

// childEnv is the environment of the command: the OTLP exporter variables
// point to the receiver. Signal-specific endpoints are removed, because
// they would win over OTEL_EXPORTER_OTLP_ENDPOINT.
func childEnv(env []string, endpoint, protocol string) []string {
	out := make([]string, 0, len(env)+3)
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "OTEL_EXPORTER_OTLP_") &&
			(strings.HasSuffix(k, "_ENDPOINT") || strings.HasSuffix(k, "_PROTOCOL") || strings.HasSuffix(k, "_INSECURE")) {
			continue
		}
		out = append(out, kv)
	}
	return append(out,
		"OTEL_EXPORTER_OTLP_ENDPOINT="+endpoint,
		"OTEL_EXPORTER_OTLP_PROTOCOL="+protocol,
		"OTEL_EXPORTER_OTLP_INSECURE=true",
	)
}

// sink is the OTLP receiver of `contract run`: it keeps all items.
type sink struct {
	mu    sync.Mutex
	items []Item
	bad   string // the first refused request
}

func (s *sink) add(msg proto.Message) {
	more := walk(msg, runSource)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items = append(s.items, more...)
}

func (s *sink) refuse(why string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.bad == "" {
		s.bad = why
	}
}

func (s *sink) collected() []Item {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.items
}

func (s *sink) failure() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.bad
}

// listen starts the receiver of the protocol on a free port of 127.0.0.1
// and gives the endpoint for the command.
func (s *sink) listen(ctx context.Context, protocol string) (endpoint string, closeAll func(), err error) {
	lis, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	endpoint = "http://" + lis.Addr().String()
	if protocol == ProtoGRPC {
		srv := grpc.NewServer(grpc.MaxRecvMsgSize(MaxInput))
		for _, sig := range model.AllSignals {
			srv.RegisterService(s.grpcService(sig), nil)
		}
		go func() { _ = srv.Serve(lis) }()
		return endpoint, srv.Stop, nil
	}
	srv := &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(lis) }()
	return endpoint, func() { _ = srv.Close() }, nil
}

func (s *sink) grpcService(sig model.Signal) *grpc.ServiceDesc {
	return &grpc.ServiceDesc{
		ServiceName: otlpgrpc.ServiceName(sig),
		HandlerType: (*any)(nil),
		Methods: []grpc.MethodDesc{{
			MethodName: "Export",
			Handler: func(_ any, _ context.Context, dec func(any) error, _ grpc.UnaryServerInterceptor) (any, error) {
				msg := model.NewRequest(sig)
				if err := dec(msg); err != nil {
					s.refuse(err.Error())
					return nil, err
				}
				model.ResolveRefs(msg)
				s.add(msg)
				// An empty message: the wire form of an export response with
				// no partial success.
				return &emptypb.Empty{}, nil
			},
		}},
	}
}

// ServeHTTP receives OTLP/HTTP, protobuf or JSON.
func (s *sink) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	i := slices.IndexFunc(model.AllSignals, func(sig model.Signal) bool { return sig.HTTPPath() == r.URL.Path })
	if i < 0 {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	data, err := compression.Decode(strings.ToLower(r.Header.Get("Content-Encoding")), r.Body, MaxInput)
	if err == nil && len(data) > MaxInput {
		err = fmt.Errorf("body larger than %d MiB", MaxInput>>20)
	}
	ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	msg := model.NewRequest(model.AllSignals[i])
	if err == nil {
		if ct == "application/json" {
			err = otlpjson.Unmarshal(data, msg)
		} else {
			err = model.Unmarshal(data, msg)
		}
	}
	if err != nil {
		s.refuse(err.Error())
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.add(msg)
	if ct == "application/json" {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, "{}")
		return
	}
	w.Header().Set("Content-Type", "application/x-protobuf")
	w.WriteHeader(http.StatusOK)
}

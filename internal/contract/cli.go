package contract

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/eenchev/otel-swissknife/internal/model"
)

// Exit codes of the CLI.
const (
	ExitPass  = 0
	ExitFail  = 1 // a contract failed
	ExitUsage = 2 // bad flags, contract or input
)

const usage = `Usage:
  otel-swissknife contract check -contract FILE [flags] [INPUT ...]
  otel-swissknife contract run -contract FILE [flags] -- COMMAND [ARG ...]
  otel-swissknife contract fixture [flags] [INPUT ...] > FIXTURE.json

check: checks telemetry against contracts. An INPUT is a capture bundle,
an OTLP/JSON file (one export request, or one per line) or an OTLP
protobuf file (one request, or length-prefixed requests as the Collector
file exporter writes them; set -signal, or put the signal in the file
name). "-" reads stdin. With -proxy, the items of a capture of a running proxy are checked
too. The password for -username comes from the OTEL_SWISSKNIFE_PASSWORD
variable or from -password-file. The TLS flags set the CA and an optional
client certificate (mTLS) for an https proxy.

run: starts an OTLP receiver on 127.0.0.1, runs COMMAND with
OTEL_EXPORTER_OTLP_ENDPOINT and OTEL_EXPORTER_OTLP_PROTOCOL set to it,
and checks all items that COMMAND sends. The output of COMMAND goes to
stderr.

fixture: writes the INPUTs (and the capture of -proxy) as OTLP/JSON, one
export request on each line: a fixture for check. -redact masks secrets
and personal data.

Exit code: 0 when all contracts pass, 1 when a contract fails (or, for
run, when COMMAND fails), 2 for an error.

Flags:
`

// commands are the subcommands of contract.
var commands = []string{cmdCheck, cmdRun, cmdFixture}

const (
	cmdCheck   = "check"
	cmdRun     = "run"
	cmdFixture = "fixture"
)

var formats = []string{"text", "json", "junit", "markdown", "sarif"}

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(v string) error { *m = append(*m, v); return nil }

type cliFlags struct {
	contracts     multi
	format, proxy string
	capture       string
	baseline      string
	signal        string
	redact        bool
	reports       multi
	download      bool
	strict        bool
	timeout       time.Duration
	conn          proxyConn
	run           runFlags
}

// common adds the flags of check and run.
func (f *cliFlags) common(fs *flag.FlagSet) {
	fs.Var(&f.contracts, "contract", "contract file (YAML or JSON), repeatable")
	fs.StringVar(&f.format, "format", "text", "output format: "+strings.Join(formats, ", "))
	fs.BoolVar(&f.strict, "strict", false, "fail also when a warning rule fails")
	fs.StringVar(&f.baseline, "baseline", "", "JSON output of an earlier check: fail only for new problems")
	fs.Var(&f.reports, "report", "also write FORMAT:FILE, such as sarif:results.sarif, repeatable")
	fs.BoolVar(&f.download, "registry-download", false,
		"allow registry rules to download remote Weaver registries (archives, GitHub repositories)")
}

// Main runs the contract command with its arguments (after "contract")
// and returns the exit code.
func Main(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 || !slices.Contains(commands, args[0]) {
		fmt.Fprint(stderr, usage)
		return ExitUsage
	}
	fs := flag.NewFlagSet("contract "+args[0], flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, usage); fs.PrintDefaults() }
	var f cliFlags
	switch args[0] {
	case cmdRun:
		f.common(fs)
		f.run.flags(fs)
	case cmdFixture:
		fs.BoolVar(&f.redact, "redact", false, "mask secrets and personal data, as a redacted capture bundle does")
	default:
		f.common(fs)
	}
	if args[0] != cmdRun {
		fs.StringVar(&f.signal, "signal", "", "the signal of OTLP protobuf inputs: traces, metrics, logs or profiles")
		fs.StringVar(&f.proxy, "proxy", "", "URL of a running proxy UI/API, such as http://localhost:8080")
		fs.StringVar(&f.capture, "capture", "", "with -proxy: the capture id, such as tail-traces")
		fs.DurationVar(&f.timeout, "timeout", 30*time.Second, "with -proxy: timeout of the download")
		f.conn.flags(fs)
	}
	if err := fs.Parse(args[1:]); err != nil {
		return ExitUsage
	}
	switch args[0] {
	case cmdRun:
		return mainRun(f, fs.Args(), stdin, stdout, stderr)
	case cmdFixture:
		return mainFixture(f, fs.Args(), stdin, stdout, stderr)
	}
	results, err := runCheck(f, fs.Args(), stdin)
	return finish(f, results, err, stdout, stderr)
}

// finish writes the results and gives the exit code.
func finish(f cliFlags, results []Result, err error, stdout, stderr io.Writer) int {
	if err == nil {
		err = write(stdout, f.format, results)
	}
	for _, rep := range f.reports {
		if err == nil {
			err = writeReport(rep, results)
		}
	}
	if err != nil {
		fmt.Fprintln(stderr, "contract:", err)
		return ExitUsage
	}
	for _, r := range results {
		if !r.Passed || (f.strict && r.Warnings > 0) {
			return ExitFail
		}
	}
	return ExitPass
}

// validate checks the flags of check and run.
func (f cliFlags) validate() error {
	if len(f.contracts) == 0 {
		return errors.New("-contract is required")
	}
	if !slices.Contains(formats, f.format) {
		return fmt.Errorf("-format must be one of %s, not %q", strings.Join(formats, ", "), f.format)
	}
	for _, rep := range f.reports {
		format, path, ok := strings.Cut(rep, ":")
		if !ok || path == "" || !slices.Contains(formats, format) {
			return fmt.Errorf("-report must be FORMAT:FILE with a format of %s, not %q", strings.Join(formats, ", "), rep)
		}
	}
	return nil
}

// writeReport writes one -report FORMAT:FILE.
func writeReport(rep string, results []Result) error {
	format, path, _ := strings.Cut(rep, ":")
	out, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := write(out, format, results); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func runCheck(f cliFlags, inputs []string, stdin io.Reader) ([]Result, error) {
	if err := f.validate(); err != nil {
		return nil, err
	}
	items, err := gather(f, inputs, stdin)
	if err != nil {
		return nil, err
	}
	return checkAll(f, items)
}

// gather reads the items of the inputs and of the capture of -proxy.
func gather(f cliFlags, inputs []string, stdin io.Reader) ([]Item, error) {
	var sig model.Signal
	if f.signal != "" {
		var err error
		if sig, err = model.ParseSignal(f.signal); err != nil {
			return nil, fmt.Errorf("-signal: %w", err)
		}
	}
	if (f.proxy == "") != (f.capture == "") {
		return nil, errors.New("-proxy and -capture go together")
	}
	if err := f.conn.validate(f.proxy != ""); err != nil {
		return nil, err
	}
	if len(inputs) == 0 && f.proxy == "" {
		return nil, errors.New("give an INPUT file or -proxy and -capture")
	}
	items, err := readInputs(inputs, stdin, sig)
	if err != nil {
		return nil, err
	}
	if f.proxy != "" {
		more, err := fetch(f)
		if err != nil {
			return nil, err
		}
		items = append(items, more...)
	}
	return items, nil
}

// checkAll checks the items against each contract file.
func checkAll(f cliFlags, items []Item) ([]Result, error) {
	var base *Baseline
	if f.baseline != "" {
		var err error
		if base, err = ReadBaseline(f.baseline); err != nil {
			return nil, err
		}
	}
	var out []Result
	for _, path := range f.contracts {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		c, err := ParseWith(data, Options{Dir: filepath.Dir(path), Download: f.download})
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		if c.Name == "" {
			c.Name = path
		}
		res, err := CheckWith(c, items, base)
		if err != nil {
			return nil, err
		}
		res.File = path
		out = append(out, res)
	}
	return out, nil
}

func readInputs(inputs []string, stdin io.Reader, sig model.Signal) ([]Item, error) {
	var items []Item
	for _, in := range inputs {
		more, err := readInput(in, stdin, sig)
		if err != nil {
			return nil, err
		}
		items = append(items, more...)
	}
	return items, nil
}

func readInput(in string, stdin io.Reader, sig model.Signal) ([]Item, error) {
	if in == "-" {
		return ReadAs(stdin, in, sig)
	}
	f, err := os.Open(in) //nolint:gosec // an input file that the user gave
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return ReadAs(f, in, sig)
}

func write(w io.Writer, format string, results []Result) error {
	switch format {
	case "json":
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(results)
	case "junit":
		return writeJUnit(w, results)
	case "markdown":
		return writeMarkdown(w, results)
	case "sarif":
		return writeSARIF(w, results)
	}
	for _, r := range results {
		writeText(w, r)
	}
	return nil
}

func writeText(w io.Writer, r Result) {
	verdict := "PASSED"
	if !r.Passed {
		verdict = "FAILED"
	}
	fmt.Fprintf(w, "Contract %q %s: %s, %s, %s\n", r.Contract, verdict,
		plural(r.Errors, "error"), plural(r.Warnings, "warning"), plural(r.Items, "item"))
	for _, rr := range r.Rules {
		fmt.Fprintf(w, "  %s  %s (%s, %s): %s\n", strings.ToUpper(rr.Status), rr.Name, rr.Signal, rr.Severity, summary(rr))
		for _, p := range rr.Problems {
			fmt.Fprintf(w, "        %s\n", p.Line())
		}
	}
}

func summary(rr RuleResult) string {
	switch rr.Status {
	case StatusSkip:
		return "no " + string(rr.Signal) + " in the input"
	case StatusPass:
		return plural(rr.Checked, "item") + " checked"
	}
	return fmt.Sprintf("%s, %d of %s fail", plural(rr.Violations, "violation"), rr.Failed, plural(rr.Checked, "item"))
}

// Line is the violation on one line.
func (v Violation) Line() string {
	s := v.Check
	if v.Field != "" {
		s += " " + v.Field
	}
	s += ": " + v.Detail
	var at []string
	if v.Item != "" {
		at = append(at, fmt.Sprintf("%q", v.Item))
	}
	if v.Service != "" {
		at = append(at, "service "+v.Service)
	}
	if v.Seq != 0 {
		at = append(at, fmt.Sprintf("seq %d", v.Seq))
	}
	if v.TraceID != "" {
		at = append(at, "trace "+v.TraceID)
	}
	if v.Source != "" {
		at = append(at, v.Source)
	}
	if len(at) > 0 {
		s += " [" + strings.Join(at, ", ") + "]"
	}
	return s
}

// Line is the problem on one line: the first violation, and the count.
func (p Problem) Line() string {
	if p.Count == 1 {
		return p.Violation.Line()
	}
	return fmt.Sprintf("%s (%d times, first shown)", p.Violation.Line(), p.Count)
}

type junitSuites struct {
	XMLName xml.Name     `xml:"testsuites"`
	Suites  []junitSuite `xml:"testsuite"`
}

type junitSuite struct {
	Name     string      `xml:"name,attr"`
	Tests    int         `xml:"tests,attr"`
	Failures int         `xml:"failures,attr"`
	Skipped  int         `xml:"skipped,attr"`
	Cases    []junitCase `xml:"testcase"`
}

type junitCase struct {
	Name      string        `xml:"name,attr"`
	Classname string        `xml:"classname,attr"`
	Failure   *junitFailure `xml:"failure,omitempty"`
	Skipped   *struct{}     `xml:"skipped,omitempty"`
	SystemOut *junitText    `xml:"system-out,omitempty"`
}

type junitFailure struct {
	Message string `xml:"message,attr"`
	Type    string `xml:"type,attr"`
	Text    string `xml:",cdata"`
}

type junitText struct {
	Text string `xml:",cdata"`
}

// writeJUnit writes JUnit XML: a test suite per contract, a test case per
// rule. A failed warning rule passes, with its violations as output.
func writeJUnit(w io.Writer, results []Result) error {
	out := junitSuites{}
	for _, r := range results {
		s := junitSuite{Name: r.Contract, Tests: len(r.Rules)}
		for _, rr := range r.Rules {
			c := junitCase{Name: rr.Name, Classname: r.Contract + "." + string(rr.Signal)}
			lines := make([]string, 0, len(rr.Problems))
			for _, p := range rr.Problems {
				lines = append(lines, p.Line())
			}
			text := strings.Join(lines, "\n")
			switch {
			case rr.Status == StatusSkip:
				c.Skipped = &struct{}{}
				s.Skipped++
			case rr.Status == StatusFail && rr.Severity == SevError:
				c.Failure = &junitFailure{Message: summary(rr), Type: rr.Severity, Text: text}
				s.Failures++
			case rr.Status == StatusFail:
				c.SystemOut = &junitText{"warning: " + summary(rr) + "\n" + text}
			}
			s.Cases = append(s.Cases, c)
		}
		out.Suites = append(out.Suites, s)
	}
	if _, err := io.WriteString(w, xml.Header); err != nil {
		return err
	}
	enc := xml.NewEncoder(w)
	enc.Indent("", "  ")
	if err := enc.Encode(out); err != nil {
		return err
	}
	_, err := io.WriteString(w, "\n")
	return err
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

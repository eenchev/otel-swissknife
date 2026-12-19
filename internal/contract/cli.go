package contract

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"
)

// Exit codes of the CLI.
const (
	ExitPass  = 0
	ExitFail  = 1 // a contract failed
	ExitUsage = 2 // bad flags, contract or input
)

const usage = `Usage: otel-swissknife contract check -contract FILE [flags] [INPUT ...]

Checks telemetry against contracts. An INPUT is a capture bundle or an
OTLP/JSON file (one export request, or one per line). "-" reads stdin.
With -proxy, the items of a capture of a running proxy are checked too.

Exit code: 0 when all contracts pass, 1 when a contract fails, 2 for an
error.

Flags:
`

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(v string) error { *m = append(*m, v); return nil }

type cliFlags struct {
	contracts     multi
	format, proxy string
	capture       string
	strict        bool
	timeout       time.Duration
}

// Main runs the contract command with its arguments (after "contract")
// and returns the exit code.
func Main(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "check" {
		fmt.Fprint(stderr, usage)
		return ExitUsage
	}
	fs := flag.NewFlagSet("contract check", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, usage); fs.PrintDefaults() }
	var f cliFlags
	fs.Var(&f.contracts, "contract", "contract file (YAML or JSON), repeatable")
	fs.StringVar(&f.format, "format", "text", "output format: text, json or junit")
	fs.BoolVar(&f.strict, "strict", false, "fail also when a warning rule fails")
	fs.StringVar(&f.proxy, "proxy", "", "URL of a running proxy UI/API, such as http://localhost:8080")
	fs.StringVar(&f.capture, "capture", "", "with -proxy: the capture id, such as tail-traces")
	fs.DurationVar(&f.timeout, "timeout", 30*time.Second, "with -proxy: timeout of the download")
	if err := fs.Parse(args[1:]); err != nil {
		return ExitUsage
	}
	results, err := runCheck(f, fs.Args(), stdin)
	if err != nil {
		fmt.Fprintln(stderr, "contract:", err)
		return ExitUsage
	}
	if err := write(stdout, f.format, results); err != nil {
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

func runCheck(f cliFlags, inputs []string, stdin io.Reader) ([]Result, error) {
	if len(f.contracts) == 0 {
		return nil, errors.New("-contract is required")
	}
	if !slices.Contains([]string{"text", "json", "junit"}, f.format) {
		return nil, fmt.Errorf("-format must be text, json or junit, not %q", f.format)
	}
	if (f.proxy == "") != (f.capture == "") {
		return nil, errors.New("-proxy and -capture go together")
	}
	if len(inputs) == 0 && f.proxy == "" {
		return nil, errors.New("give an INPUT file or -proxy and -capture")
	}
	items, err := readInputs(inputs, stdin)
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
	var out []Result
	for _, path := range f.contracts {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		c, err := Parse(data)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		if c.Name == "" {
			c.Name = path
		}
		res, err := Check(c, items)
		if err != nil {
			return nil, err
		}
		out = append(out, res)
	}
	return out, nil
}

func readInputs(inputs []string, stdin io.Reader) ([]Item, error) {
	var items []Item
	for _, in := range inputs {
		more, err := readInput(in, stdin)
		if err != nil {
			return nil, err
		}
		items = append(items, more...)
	}
	return items, nil
}

func readInput(in string, stdin io.Reader) ([]Item, error) {
	if in == "-" {
		return Read(stdin, in)
	}
	f, err := os.Open(in)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return Read(f, in)
}

// fetch downloads the capture as a bundle without redaction. User info in
// the URL is sent as basic authentication.
func fetch(f cliFlags) ([]Item, error) {
	base, err := url.Parse(strings.TrimSuffix(f.proxy, "/"))
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") {
		return nil, fmt.Errorf("-proxy %q is not an http or https URL", f.proxy)
	}
	u := base.JoinPath("api", "v1", "captures", url.PathEscape(f.capture), "bundle")
	u.RawQuery = url.Values{"redact": {"false"}}.Encode()
	ctx, cancel := context.WithTimeout(context.Background(), f.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), http.NoBody)
	if err != nil {
		return nil, err
	}
	if pw, ok := base.User.Password(); ok {
		req.SetBasicAuth(base.User.Username(), pw)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("capture %s: %s: %s", f.capture, resp.Status, strings.TrimSpace(string(b)))
	}
	return Read(resp.Body, "capture "+f.capture)
}

func write(w io.Writer, format string, results []Result) error {
	switch format {
	case "json":
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(results)
	case "junit":
		return writeJUnit(w, results)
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

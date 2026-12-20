// Command otelcolupdate finds the newest Collector releases and updates
// the Collector versions of the repository (docs/collector-compatibility.md):
//
//   - It writes tools/otelcol-versions.txt: the newest release, and the
//     releases 5 and 10 minor versions before it, each with the SHA-256 of
//     its core linux/amd64 archive. The conformance job tests these.
//   - It prints the catalog window (the newest 11 minor releases, oldest
//     first) for `make catalog`, or nothing when the catalog has it.
//
// For each minor release, the window takes the newest patch release that
// has release archives. A release without archives yet is skipped, thus a
// later run takes it.
//
//	go run ./tools/otelcolupdate [-newest VERSION]
//
// -newest takes no release after VERSION.
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
)

const (
	releasesRepo = "https://github.com/open-telemetry/opentelemetry-collector-releases"
	windowSize   = 11
	// conformanceStep is the distance in minor releases between the
	// versions of the conformance job.
	conformanceStep = 5
)

// downloadBase is a variable for the tests.
var downloadBase = releasesRepo + "/releases/download"

var client = &http.Client{Timeout: 10 * time.Minute}

type version struct{ major, minor, patch int }

func parseVersion(s string) (version, bool) {
	var v version
	s = strings.TrimPrefix(s, "v")
	n, err := fmt.Sscanf(s, "%d.%d.%d", &v.major, &v.minor, &v.patch)
	if err != nil || n != 3 || v.String() != s {
		return version{}, false
	}
	return v, true
}

func (v version) String() string { return fmt.Sprintf("%d.%d.%d", v.major, v.minor, v.patch) }

func (v version) compare(o version) int {
	if c := v.major - o.major; c != 0 {
		return c
	}
	if c := v.minor - o.minor; c != 0 {
		return c
	}
	return v.patch - o.patch
}

func sameMinor(a, b version) bool { return a.major == b.major && a.minor == b.minor }

// parseTags reads the release versions from `git ls-remote --tags --refs`
// output. It skips the nightly and other prerelease tags.
func parseTags(out string) []version {
	var vs []version
	for line := range strings.Lines(out) {
		_, ref, ok := strings.Cut(strings.TrimSpace(line), "refs/tags/")
		if !ok {
			continue
		}
		if v, ok := parseVersion(ref); ok {
			vs = append(vs, v)
		}
	}
	return vs
}

// window gives, for the newest windowSize minor releases up to newest
// (zero: no limit), the newest patch release that has archives. Oldest
// first.
func window(tags []version, newest version, hasArchive func(version) (bool, error)) ([]version, error) {
	tags = slices.Clone(tags)
	slices.SortFunc(tags, func(a, b version) int { return b.compare(a) })
	var out []version
	for _, v := range tags {
		if len(out) == windowSize {
			break
		}
		if newest != (version{}) && v.compare(newest) > 0 {
			continue
		}
		if len(out) > 0 && sameMinor(out[len(out)-1], v) {
			continue
		}
		ok, err := hasArchive(v)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, v)
		}
	}
	slices.Reverse(out)
	return out, nil
}

// conformance gives the versions of the conformance job: the newest of
// the window, and the ones conformanceStep and 2*conformanceStep minor
// releases before it. Newest first.
func conformance(win []version) []version {
	var out []version
	for i := len(win) - 1; i >= 0 && len(out) < 3; i -= conformanceStep {
		out = append(out, win[i])
	}
	return out
}

func archiveURL(v version) string {
	return fmt.Sprintf("%s/v%s/otelcol_%s_linux_amd64.tar.gz", downloadBase, v, v)
}

// hasArchive reports whether the core archive of v is there. Any answer
// other than found or not found is an error: a network problem must not
// take a release out of the window.
func hasArchive(v version) (bool, error) {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodHead, archiveURL(v), http.NoBody)
	if err != nil {
		return false, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return false, err
	}
	_ = resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		return true, nil
	case http.StatusNotFound:
		return false, nil
	}
	return false, fmt.Errorf("check %s: %s", archiveURL(v), resp.Status)
}

func archiveSHA(v version) (string, error) {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, archiveURL(v), http.NoBody)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download %s: %s", archiveURL(v), resp.Status)
	}
	h := sha256.New()
	if _, err := io.Copy(h, resp.Body); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// versionsFile is tools/otelcol-versions.txt: comment lines, then lines
// of "version sha256".
type versionsFile struct {
	header []string
	sums   map[string]string
}

func readVersionsFile(path string) (versionsFile, error) {
	f := versionsFile{sums: map[string]string{}}
	b, err := os.ReadFile(path)
	if err != nil {
		return f, err
	}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "#") {
			f.header = append(f.header, line)
			continue
		}
		if fields := strings.Fields(line); len(fields) == 2 {
			f.sums[fields[0]] = fields[1]
		}
	}
	return f, sc.Err()
}

// render writes the file for the versions, newest first. It takes the
// known sums, and gets the others with sum.
func (f versionsFile) render(vs []version, sum func(version) (string, error)) (string, error) {
	var b strings.Builder
	for _, h := range f.header {
		b.WriteString(h + "\n")
	}
	for _, v := range vs {
		s, ok := f.sums[v.String()]
		if !ok {
			var err error
			if s, err = sum(v); err != nil {
				return "", err
			}
		}
		fmt.Fprintf(&b, "%s %s\n", v, s)
	}
	return b.String(), nil
}

func catalogVersions(path string) ([]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c struct {
		Versions []string `json:"versions"`
	}
	err = json.Unmarshal(b, &c)
	return c.Versions, err
}

func gitTags() (string, error) {
	out, err := exec.CommandContext(context.Background(), "git", "ls-remote", "--tags", "--refs", releasesRepo).Output()
	return string(out), err
}

type deps struct {
	tags       func() (string, error)
	hasArchive func(version) (bool, error)
	sum        func(version) (string, error)
}

// findWindow lists the releases and gives the catalog window. Without
// newest, the window must not end before the catalog (have) does.
func findWindow(newest string, have []string, d deps) ([]version, error) {
	var limit version
	if newest != "" {
		var ok bool
		if limit, ok = parseVersion(newest); !ok {
			return nil, fmt.Errorf("bad -newest %q", newest)
		}
	}
	out, err := d.tags()
	if err != nil {
		return nil, fmt.Errorf("list the Collector releases: %w", err)
	}
	win, err := window(parseTags(out), limit, d.hasArchive)
	if err != nil {
		return nil, err
	}
	if len(win) < 2 {
		return nil, errors.New("found fewer than 2 Collector releases with archives")
	}
	if len(have) > 0 && newest == "" {
		if last, ok := parseVersion(have[len(have)-1]); ok && win[len(win)-1].compare(last) < 0 {
			return nil, fmt.Errorf("the newest release %s is older than the catalog's %s", win[len(win)-1], last)
		}
	}
	return win, nil
}

// run updates the versions file and returns the catalog window to build,
// or "" when the catalog has the window.
func run(versionsPath, catalogPath, newest string, d deps) (string, error) {
	have, err := catalogVersions(catalogPath)
	if err != nil {
		return "", err
	}
	win, err := findWindow(newest, have, d)
	if err != nil {
		return "", err
	}
	f, err := readVersionsFile(versionsPath)
	if err != nil {
		return "", err
	}
	text, err := f.render(conformance(win), d.sum)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(versionsPath, []byte(text), 0o644); err != nil { //nolint:gosec // a tracked text file
		return "", err
	}
	want := make([]string, len(win))
	for i, v := range win {
		want[i] = v.String()
	}
	if slices.Equal(have, want) {
		return "", nil
	}
	return strings.Join(want, " "), nil
}

func main() {
	versions := flag.String("versions", "tools/otelcol-versions.txt", "the conformance versions file")
	catalog := flag.String("catalog", "internal/lint/catalog/otelcol.json", "a catalog file with the current window")
	newest := flag.String("newest", "", "take no release after this version")
	flag.Parse()
	win, err := run(*versions, *catalog, *newest, deps{tags: gitTags, hasArchive: hasArchive, sum: archiveSHA})
	if err != nil {
		log.Fatal(err)
	}
	if win != "" {
		fmt.Println(win)
	}
}

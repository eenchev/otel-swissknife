package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func writeRelease(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestBuild(t *testing.T) {
	dir := t.TempDir()
	writeRelease(t, dir, "otelcol-0.1.0.yaml", "receivers: [{name: otlp, stability: {traces: Beta}}]\n")
	writeRelease(t, dir, "otelcol-0.2.0.yaml", "receivers: [{name: otlp, stability: {traces: Stable}}]\n")
	writeRelease(t, dir, "otelcol-0.3.0.yaml", "receivers: [{name: otlp, stability: {traces: Stable}}, {name: kafka}]\n")
	writeRelease(t, dir, "notes.txt", "not a release")

	cats, err := build(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	c := cats["otelcol"]
	if !slices.Equal(c.Versions, []string{"0.1.0", "0.2.0", "0.3.0"}) {
		t.Errorf("versions: %v", c.Versions)
	}
	if r := c.Components["receivers"]["otlp"]; len(r) != 2 || r[1].From != "0.2.0" || r[1].To != "0.3.0" {
		t.Errorf("otlp ranges: %+v", r)
	}

	// -versions keeps only the window.
	cats, err = build(dir, []string{"0.2.0", "0.3.0"})
	if err != nil {
		t.Fatal(err)
	}
	c = cats["otelcol"]
	if !slices.Equal(c.Versions, []string{"0.2.0", "0.3.0"}) {
		t.Errorf("versions with a filter: %v", c.Versions)
	}
	if r := c.Components["receivers"]["otlp"]; len(r) != 1 || r[0].From != "0.2.0" {
		t.Errorf("otlp ranges with a filter: %+v", r)
	}

	writeRelease(t, dir, "otelcol-0.4.0.yaml", "receivers: [")
	if _, err := build(dir, nil); err == nil {
		t.Error("no error for bad YAML")
	}
	if _, err := build(filepath.Join(dir, "none"), nil); err == nil {
		t.Error("no error for a missing directory")
	}
}

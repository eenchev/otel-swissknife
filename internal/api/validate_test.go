package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/lint"
)

func lintReq(body string) *http.Request {
	return httptest.NewRequest(http.MethodPost, "/api/v1/lint/collector", strings.NewReader(body))
}

func httpCode(err error) int {
	var he httpError
	if errors.As(err, &he) {
		return he.code
	}
	return 0
}

func TestLintValidate(t *testing.T) {
	s := &Server{}
	if _, err := s.lintCollector(lintReq(`{"config":"a: 1","validate":true}`)); httpCode(err) != http.StatusBadRequest {
		t.Errorf("off: %v", err)
	}
	if out, _ := s.lintTargets(nil); out.Validate {
		t.Error("targets: validate on")
	}
	if runtime.GOOS == "windows" {
		t.Skip("needs /bin/sh")
	}
	bin := filepath.Join(t.TempDir(), "otelcol")
	script := "#!/bin/sh\necho \"'receivers' unknown type: \\\"nope\\\" for id: \\\"nope\\\" (valid values: [otlp])\" >&2\nexit 1\n"
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	s.Validator = &lint.Validator{Binary: bin, ExpandEnv: true, Info: lint.BinaryInfo{Path: bin, Version: "1"}}
	if out, _ := s.lintTargets(nil); !out.Validate || out.Validator == nil || out.Validator.Path != bin {
		t.Errorf("targets: %+v", out)
	}
	out, err := s.lintCollector(lintReq(`{"config":"receivers:\n  nope: {}\n","validate":true}`))
	if err != nil {
		t.Fatal(err)
	}
	last := out.Diagnostics[len(out.Diagnostics)-1]
	if last.Line != 2 || !strings.Contains(last.Message, "otelcol validate") {
		t.Errorf("diagnostics: %+v", out.Diagnostics)
	}
	if s.Validator.ExpandEnv != true {
		t.Error("the request changed the server validator")
	}
	s.validating.Store(true)
	if _, err := s.lintCollector(lintReq(`{"config":"a: 1","validate":true}`)); httpCode(err) != http.StatusConflict {
		t.Errorf("busy: %v", err)
	}
	s.validating.Store(false)
	s.Validator = &lint.Validator{Binary: filepath.Join(t.TempDir(), "none")}
	if _, err := s.lintCollector(lintReq(`{"config":"a: 1","validate":true}`)); httpCode(err) != http.StatusBadGateway {
		t.Errorf("missing binary: %v", err)
	}
}

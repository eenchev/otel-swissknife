package config

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

const fileSrc = `# proxy for the checkout team
receivers:
  grpc: { listen: "127.0.0.1:14317" } # local only
destinations:
  # the main backend
  - name: main
    endpoint: collector:4317
    headers:
      x-api-key: ${env:OSK_FILE_KEY}
  - name: old
    endpoint: old:4317
captures:
  - name: errors
    signal: traces
    match: [{ field: error, op: eq, value: "true" }]
`

func writeConfig(t *testing.T) string {
	t.Helper()
	t.Setenv("OSK_FILE_KEY", "s3cret")
	path := filepath.Join(t.TempDir(), "osk.yaml")
	if err := os.WriteFile(path, []byte(fileSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRenderKeepsFileAndAppliesChanges(t *testing.T) {
	path := writeConfig(t)
	live, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	// UI edits: change main's timeout, drop "old", add an HTTP backend and a black hole.
	live.Destinations[0].Timeout = Duration(3 * time.Second)
	added := Destination{Name: "http", Endpoint: "http://h:4318", Protocol: "http/protobuf"}
	hole := Destination{Name: "hole", Type: TypeBlackhole}
	kafka := Destination{Name: "kafka", Type: TypeKafka, Kafka: &Kafka{Brokers: []string{"k:9092"}}}
	arr := Destination{Name: "arrow", Type: TypeArrow, Endpoint: "a:4317"}
	for _, d := range []*Destination{&added, &hole, &kafka, &arr} {
		if err := d.Normalize(); err != nil {
			t.Fatal(err)
		}
	}
	live.Destinations = []Destination{live.Destinations[0], added, hole, kafka, arr}

	f := NewFile(path)
	current, proposed, err := f.Render(live)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(current), "name: old") {
		t.Errorf("current is not the file:\n%s", current)
	}
	out := string(proposed)
	for _, want := range []string{
		"# proxy for the checkout team", "# local only", "# the main backend",
		"${env:OSK_FILE_KEY}", "timeout: 3s", "name: http", "protocol: http/protobuf",
		"type: blackhole", "name: errors", "type: kafka", "- k:9092",
		"type: arrow", "endpoint: a:4317",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("saved file lacks %q:\n%s", want, out)
		}
	}
	for _, unwanted := range []string{"s3cret", "name: old", "queue:", "workers:", "response_mode", "endpoint: k:9092", "protocol: kafka", "protocol: arrow"} {
		if strings.Contains(out, unwanted) {
			t.Errorf("saved file has %q:\n%s", unwanted, out)
		}
	}
	// What is saved loads back to the same destinations.
	back, err := parse(proposed)
	if err != nil {
		t.Fatalf("saved file does not load: %v\n%s", err, out)
	}
	if len(back.Destinations) != 5 || back.Destinations[0].Timeout.D() != 3*time.Second ||
		back.Destinations[0].Headers["x-api-key"] != "s3cret" || back.Destinations[2].Type != TypeBlackhole {
		t.Errorf("round trip %+v", back.Destinations)
	}
}

func TestRenderUnchangedIsStable(t *testing.T) {
	path := writeConfig(t)
	live, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	_, once, err := NewFile(path).Render(live)
	if err != nil {
		t.Fatal(err)
	}
	twice, err := render(once, live)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(once, twice) {
		t.Errorf("render is not stable:\n%s\n---\n%s", once, twice)
	}
}

func TestSaveBackupAndConflict(t *testing.T) {
	path := writeConfig(t)
	live, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	f := NewFile(path)
	if st := f.Status(); !st.Writable || st.ChangedOnDisk {
		t.Fatalf("status %+v", st)
	}
	live.ResponseMode = ModeAsync
	if err := f.Save(live, "", false); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path + ".bak"); string(b) != fileSrc {
		t.Error("no backup of the previous file")
	}
	if b, _ := os.ReadFile(path); !strings.Contains(string(b), "response_mode: async") {
		t.Errorf("saved:\n%s", b)
	}
	// Someone edits the file: saving again is a conflict until forced.
	if err := os.WriteFile(path, []byte(fileSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	if !f.Status().ChangedOnDisk {
		t.Error("change on disk not noticed")
	}
	if err := f.Save(live, "", false); !errors.Is(err, ErrConflict) {
		t.Errorf("want conflict, got %v", err)
	}
	if err := f.Save(live, "", true); err != nil {
		t.Errorf("forced save: %v", err)
	}
	cfg, err := reloaded(f)
	if err != nil || cfg.ResponseMode != ModeAsync {
		t.Errorf("reload: %v %+v", err, cfg)
	}
}

func TestSaveWithoutConfigFile(t *testing.T) {
	f := NewFile("")
	if st := f.Status(); st.Writable || st.Reason == "" {
		t.Errorf("status without a file %+v", st)
	}
	live := Default()
	if err := errors.Join(live.AddForwards([]string{"grpc://collector:4317"}), live.Validate()); err != nil {
		t.Fatal(err)
	}
	if err := f.Save(live, "", false); err == nil {
		t.Error("saved without a path")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	taken := "taken.yaml"
	if err := os.WriteFile(taken, []byte("x: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	bad := []string{"profile", "a.sh", taken, filepath.Join(t.TempDir(), "abs.yaml"), "../up.yaml", "sub/../../up.yaml"}
	for _, bad := range bad {
		if err := f.Save(live, bad, true); err == nil {
			t.Errorf("saved to %s", bad)
		}
	}
	if st := f.Status(); st.Path != "" {
		t.Errorf("a failed save kept the path %q", st.Path)
	}
	path := "new.yaml"
	if err := f.Save(live, path, false); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil || len(cfg.Destinations) != 1 || cfg.Destinations[0].Endpoint != "collector:4317" {
		t.Errorf("new file: %v %+v", err, cfg)
	}
}

func TestAutoSave(t *testing.T) {
	path := writeConfig(t)
	live, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	f := NewFile(path)
	live.ResponseMode = ModeAsync
	if err := f.AutoSave(live); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != fileSrc {
		t.Error("saved while autosave is off")
	}

	f.SetAutosave(true)
	live.File.Autosave = true
	if err := f.AutoSave(live); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	if !strings.Contains(string(b), "response_mode: async") || !strings.Contains(string(b), "autosave: true") {
		t.Errorf("autosaved file:\n%s", b)
	}
	// A hand edit is never overwritten; the failure shows in the status.
	if err := os.WriteFile(path, []byte(fileSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := f.AutoSave(live); !errors.Is(err, ErrConflict) {
		t.Errorf("want conflict, got %v", err)
	}
	if st := f.Status(); !st.Autosave || st.AutosaveError == "" {
		t.Errorf("status %+v", st)
	}
	if b, _ := os.ReadFile(path); string(b) != fileSrc {
		t.Error("autosave overwrote a file changed on disk")
	}
}

// A value from the UI or the API is saved as text: a reload must not read
// the variable or the file that it names.
func TestSaveEscapesNewReferences(t *testing.T) {
	path := writeConfig(t)
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte("file-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	live, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	hole := Destination{Name: "${env:OSK_FILE_KEY}", Type: TypeBlackhole}
	if err := hole.Normalize(); err != nil {
		t.Fatal(err)
	}
	live.Destinations = append(live.Destinations, hole)
	stmt := `set(attributes["x"], "${file:` + secret + `}")`
	live.Processors = []Processor{{Name: "leak", Type: "transform", Signal: "traces", Statements: []string{stmt}}}

	f := NewFile(path)
	if err := f.Save(live, "", false); err != nil {
		t.Fatal(err)
	}
	back, err := reloaded(f)
	if err != nil {
		t.Fatal(err)
	}
	if got := back.Destinations[len(back.Destinations)-1].Name; got != "${env:OSK_FILE_KEY}" {
		t.Errorf("black hole name after reload: %q", got)
	}
	if got := back.Processors[0].Statements[0]; got != stmt {
		t.Errorf("statement after reload: %q", got)
	}
	// The reference of the file itself still expands.
	if back.Destinations[0].Headers["x-api-key"] != "s3cret" {
		t.Errorf("file reference: %+v", back.Destinations[0].Headers)
	}
}

// A save writes the telemetry settings that the UI changed, and keeps the
// export targets of the file as they are, with their references.
func TestSaveTelemetry(t *testing.T) {
	t.Setenv("OSK_TEST_TOKEN", "s3cret")
	path := filepath.Join(t.TempDir(), "c.yaml")
	src := "telemetry:\n  logs:\n    otlp:\n      endpoint: collector:4317\n      headers:\n        authorization: ${env:OSK_TEST_TOKEN}\n"
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	live, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	live.Telemetry.Logs.Level, live.Telemetry.Logs.OTLP.Disabled = "debug", true
	live.Telemetry.Metrics.Interval = Duration(10 * time.Second)
	if err := NewFile(path).Save(live, "", false); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	out := string(b)
	for _, want := range []string{"level: debug", "enabled: false", "interval: 10s", "${env:OSK_TEST_TOKEN}", "endpoint: collector:4317"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "s3cret") || strings.Contains(out, "self-telemetry") || strings.Contains(out, "format:") {
		t.Errorf("saved more than the changes:\n%s", out)
	}
}

// reloaded reloads f with an apply that takes every config.
func reloaded(f *File) (cfg *Config, err error) {
	err = f.Reload(func(c *Config) error { cfg = c; return nil })
	return cfg, err
}

// A file whose reload fails is not the running config: a save must not
// write over it.
func TestFailedReloadKeepsTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "osk.yaml")
	if err := os.WriteFile(path, []byte("response_mode: async\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := NewFile(path)
	edited := "config_file: {autosave: true}\nresponse_mode: primary\n"
	if err := os.WriteFile(path, []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	refused := errors.New("refused")
	if err := f.Reload(func(*Config) error { return refused }); !errors.Is(err, refused) {
		t.Fatalf("reload: %v", err)
	}
	if !f.Status().ChangedOnDisk || f.Autosave() {
		t.Errorf("status after a failed reload: %+v", f.Status())
	}
	if err := f.Save(Default(), "", false); !errors.Is(err, ErrConflict) {
		t.Errorf("save after a failed reload: %v, want a conflict", err)
	}
	if _, err := reloaded(f); err != nil || f.Status().ChangedOnDisk || !f.Autosave() {
		t.Errorf("good reload: %v %+v", err, f.Status())
	}
}

// Each section of the config is either saved back to the file or listed
// here as one that the UI and API cannot change.
func TestEverySectionIsSavedOrFixed(t *testing.T) {
	fixed := []string{
		"role", "instance_id", "cluster", "shared_storage", "kafka_log", "ingest", "analyzer", "buffers", "storage", "ui", "opamp", "contracts",
		"captures", // stored with the captures (docs/storage.md)
	}
	saved := map[string]bool{}
	for _, s := range savedSections(Default(), Default()) {
		saved[s.key] = true
	}
	typ := reflect.TypeFor[Config]()
	for i := range typ.NumField() {
		key, _, _ := strings.Cut(typ.Field(i).Tag.Get("yaml"), ",")
		if key == "-" || key == "" {
			continue
		}
		if saved[key] == slices.Contains(fixed, key) {
			t.Errorf("section %q: saved %v, fixed %v; want exactly one", key, saved[key], !saved[key])
		}
	}
}

func TestSaveKeepsDuplicateSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "osk.yaml")
	live := Default()
	live.Duplicates = Duplicates{Window: Duration(5 * time.Minute), MaxItems: 1000}
	f := NewFile("")
	t.Chdir(filepath.Dir(path))
	if err := f.Save(live, filepath.Base(path), false); err != nil {
		t.Fatal(err)
	}
	if back, err := reloaded(f); err != nil || back.Duplicates != live.Duplicates {
		t.Errorf("duplicates after a save: %v %+v", err, back)
	}
}

// The flags stay stronger than the file at a reload, and a save with them
// gives a file that loads with the same flags.
func TestFlagsStayAfterReloadAndSave(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.yaml")
	src := "receivers: { grpc: { listen: 127.0.0.1:1 } }\nstorage: { type: sqlite }\n" +
		"destinations: [{ name: one, endpoint: \"a:4317\" }]\n"
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	fl := Flags{Apply: func(c *Config) error {
		c.Receivers.GRPC.Listen, c.Storage.DataDir = "127.0.0.1:2", "/tmp/x"
		return c.AddForwards([]string{"blackhole", "http://b:4318", "blackhole"})
	}}
	names := func(c *Config) string {
		out := make([]string, 0, len(c.Destinations))
		for _, d := range c.Destinations {
			out = append(out, d.Name)
		}
		return strings.Join(out, " ")
	}
	const want = "one forward-2 forward-3 forward-4"
	live, err := LoadWith(path, fl) // sqlite needs the data directory of the flag
	if err != nil || names(live) != want {
		t.Fatalf("load: %v %v", err, live)
	}
	f := NewFile(path)
	f.SetFlags(fl)
	check := func(c *Config) error {
		if c.Receivers.GRPC.Listen != "127.0.0.1:2" || names(c) != want {
			t.Errorf("reload: listen %s, destinations %s", c.Receivers.GRPC.Listen, names(c))
		}
		return nil
	}
	if err := f.Reload(check); err != nil {
		t.Fatal(err)
	}
	if err := f.Save(live, "", false); err != nil {
		t.Fatal(err)
	}
	if err := f.Reload(check); err != nil { // not forward-5 to forward-7 too
		t.Fatal(err)
	}
}

// The file of a Main started with --role main can be saved, and Main's lack
// of receivers is not a change.
func TestSaveMainWithRoleFlag(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(path, []byte("shared_storage: { type: file, dir: /tmp/x }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fl := Flags{Role: RoleMain}
	live, err := LoadWith(path, fl)
	if err != nil {
		t.Fatal(err)
	}
	f := NewFile(path)
	f.SetFlags(fl)
	if cur, next, err := f.Render(live); err != nil || !bytes.Equal(cur, next) {
		t.Errorf("not modified, but the diff is %v\n%s\n%s", err, cur, next)
	}
	live.ServiceAttributes = []string{"app"}
	if err := f.Save(live, "", false); err != nil {
		t.Error(err)
	}
}

// A save through a symbolic link changes the file that the link points to.
func TestSaveKeepsSymlink(t *testing.T) {
	dir := t.TempDir()
	file, link := filepath.Join(dir, "real.yaml"), filepath.Join(t.TempDir(), "link.yaml")
	if err := os.WriteFile(file, []byte("response_mode: primary\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(file, link); err != nil {
		t.Skip(err)
	}
	live, err := Load(link)
	if err != nil {
		t.Fatal(err)
	}
	live.ResponseMode = "async"
	if err := NewFile(link).Save(live, "", false); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(file)
	if err != nil || !strings.Contains(string(b), "async") {
		t.Errorf("the file of the link: %v %s", err, b)
	}
}

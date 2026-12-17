// Package opamp is an OpAMP server: OpenTelemetry Collectors and SDKs
// connect to it and report their description, capabilities, health and
// effective config. The server keeps a bounded registry of the agents and
// sends a remote config or a restart command to an agent that accepts it.
package opamp

import (
	"encoding/hex"
	"fmt"
	"math/bits"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/open-telemetry/opamp-go/protobufs"
)

// Agent is what the server knows about one agent.
type Agent struct {
	// ID is the instance uid (a UUID when it has 16 bytes, else hex).
	ID string `json:"id"`
	// Name, Version, Host and OS come from the agent description
	// (service.name, service.version, host.name, os.type).
	Name    string `json:"name"`
	Version string `json:"version"`
	Host    string `json:"host"`
	OS      string `json:"os"`
	// Identifying and NonIdentifying are the attributes of the description.
	Identifying    []Attribute `json:"identifying_attributes"`
	NonIdentifying []Attribute `json:"non_identifying_attributes"`
	// Capabilities are the capability names, such as AcceptsRemoteConfig.
	Capabilities []string `json:"capabilities"`
	// AcceptsRemoteConfig and AcceptsRestart tell what the server can send.
	AcceptsRemoteConfig bool `json:"accepts_remote_config"`
	AcceptsRestart      bool `json:"accepts_restart"`
	// Transport is websocket or http.
	Transport     string `json:"transport"`
	RemoteAddress string `json:"remote_address"`
	Connected     bool   `json:"connected"`
	// ConnectedAt is the start of the current (or last) connection.
	ConnectedAt time.Time `json:"connected_at"`
	LastSeen    time.Time `json:"last_seen"`
	Messages    uint64    `json:"messages"`
	// Health is the health of the agent; nil until the agent reports it.
	Health *Health `json:"health,omitempty"`
	// Components is the health of each component, such as
	// pipeline:traces/receiver:otlp.
	Components []ComponentHealth `json:"components,omitempty"`
	// RemoteConfigStatus is the status of the last remote config that the
	// agent reports.
	RemoteConfigStatus *RemoteConfigStatus `json:"remote_config_status,omitempty"`
	// RestartPending is true while a restart command waits for the agent's
	// next message (plain HTTP agents).
	RestartPending bool `json:"restart_pending"`
	// EffectiveConfig and RemoteConfig are only in the answer for one agent.
	EffectiveConfig []ConfigFile `json:"effective_config,omitempty"`
	// RemoteConfig is the last remote config that the server sent (YAML).
	RemoteConfig string `json:"remote_config,omitempty"`
}

// Attribute is one key and its value as text.
type Attribute struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// Health is the health that an agent reports.
type Health struct {
	Healthy    bool      `json:"healthy"`
	Status     string    `json:"status"`
	LastError  string    `json:"last_error,omitempty"`
	StartTime  time.Time `json:"start_time,omitzero"`
	StatusTime time.Time `json:"status_time,omitzero"`
}

// ComponentHealth is the health of one component; Name is the path of the
// component, with / between the levels.
type ComponentHealth struct {
	Name string `json:"name"`
	Health
}

// ConfigFile is one file of a config map.
type ConfigFile struct {
	Name        string `json:"name"`
	ContentType string `json:"content_type"`
	Body        string `json:"body"`
}

// RemoteConfigStatus is the status of a remote config: unset, applying,
// applied or failed.
type RemoteConfigStatus struct {
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
	// Current is true when the status is about the last config that the
	// server sent.
	Current bool `json:"current"`
}

// formatUID writes a 16-byte instance uid as a UUID.
func formatUID(b []byte) string {
	h := hex.EncodeToString(b)
	if len(b) != 16 {
		return h
	}
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// parseUID is the reverse of formatUID.
func parseUID(s string) ([]byte, error) {
	return hex.DecodeString(strings.ReplaceAll(s, "-", ""))
}

// capabilityNames are the names of the set bits, lowest first.
func capabilityNames(c uint64) []string {
	out := []string{}
	for c != 0 {
		bit := uint64(1) << bits.TrailingZeros64(c)
		c &^= bit
		name, ok := "", false
		if bit <= 1<<30 {
			name, ok = protobufs.AgentCapabilities_name[int32(bit)]
		}
		if !ok {
			name = fmt.Sprintf("0x%x", bit)
		}
		out = append(out, strings.TrimPrefix(name, "AgentCapabilities_"))
	}
	return out
}

// The capabilities that the management calls need.
const (
	capRemoteConfig = uint64(protobufs.AgentCapabilities_AgentCapabilities_AcceptsRemoteConfig)
	capRestart      = uint64(protobufs.AgentCapabilities_AgentCapabilities_AcceptsRestartCommand)
)

// setDescription copies the attributes of d into a.
func (a *Agent) setDescription(d *protobufs.AgentDescription) {
	a.Identifying, a.NonIdentifying = attributes(d.GetIdentifyingAttributes()), attributes(d.GetNonIdentifyingAttributes())
	all := slices.Concat(a.Identifying, a.NonIdentifying)
	get := func(keys ...string) string {
		for _, k := range keys {
			for _, at := range all {
				if at.Key == k && at.Value != "" {
					return at.Value
				}
			}
		}
		return ""
	}
	a.Name = get("service.name")
	a.Version = get("service.version")
	a.Host = get("host.name", "host.id")
	a.OS = get("os.type", "os.description")
}

func attributes(kvs []*protobufs.KeyValue) []Attribute {
	out := make([]Attribute, 0, len(kvs))
	for _, kv := range kvs {
		out = append(out, Attribute{Key: kv.GetKey(), Value: anyText(kv.GetValue())})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// anyText writes an attribute value as text.
func anyText(v *protobufs.AnyValue) string {
	switch x := v.GetValue().(type) {
	case *protobufs.AnyValue_StringValue:
		return x.StringValue
	case *protobufs.AnyValue_IntValue:
		return strconv.FormatInt(x.IntValue, 10)
	case *protobufs.AnyValue_DoubleValue:
		return strconv.FormatFloat(x.DoubleValue, 'g', -1, 64)
	case *protobufs.AnyValue_BoolValue:
		return strconv.FormatBool(x.BoolValue)
	case *protobufs.AnyValue_BytesValue:
		return hex.EncodeToString(x.BytesValue)
	case *protobufs.AnyValue_ArrayValue:
		parts := make([]string, 0, len(x.ArrayValue.GetValues()))
		for _, e := range x.ArrayValue.GetValues() {
			parts = append(parts, anyText(e))
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case *protobufs.AnyValue_KvlistValue:
		parts := make([]string, 0, len(x.KvlistValue.GetValues()))
		for _, kv := range x.KvlistValue.GetValues() {
			parts = append(parts, kv.GetKey()+"="+anyText(kv.GetValue()))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	}
	return ""
}

func nanoTime(n uint64) time.Time {
	if n == 0 {
		return time.Time{}
	}
	return time.Unix(0, int64(n)).UTC() //nolint:gosec // nanoseconds since 1970 fit in int64
}

func health(h *protobufs.ComponentHealth) Health {
	return Health{
		Healthy: h.GetHealthy(), Status: h.GetStatus(), LastError: h.GetLastError(),
		StartTime: nanoTime(h.GetStartTimeUnixNano()), StatusTime: nanoTime(h.GetStatusTimeUnixNano()),
	}
}

// components flattens the component health tree, sorted by name.
func components(prefix string, h *protobufs.ComponentHealth, out []ComponentHealth) []ComponentHealth {
	for name, c := range h.GetComponentHealthMap() {
		path := name
		if prefix != "" {
			path = prefix + "/" + name
		}
		out = append(out, ComponentHealth{Name: path, Health: health(c)})
		out = components(path, c, out)
	}
	if prefix == "" {
		sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	}
	return out
}

// configFiles turns a config map into files sorted by name.
func configFiles(m *protobufs.AgentConfigMap) []ConfigFile {
	out := make([]ConfigFile, 0, len(m.GetConfigMap()))
	for name, f := range m.GetConfigMap() {
		out = append(out, ConfigFile{Name: name, ContentType: f.GetContentType(), Body: string(f.GetBody())})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// limitFiles keeps the files while they have at most maxConfigBytes in
// all. The body of a file after the limit becomes a short note.
func limitFiles(files []ConfigFile) []ConfigFile {
	total := 0
	for i := range files {
		total += len(files[i].Body)
		if total > maxConfigBytes {
			files[i].Body = fmt.Sprintf("# not kept: the effective config has more than %d bytes", maxConfigBytes)
		}
	}
	return files
}

var remoteStatusNames = map[protobufs.RemoteConfigStatuses]string{
	protobufs.RemoteConfigStatuses_RemoteConfigStatuses_UNSET:    "unset",
	protobufs.RemoteConfigStatuses_RemoteConfigStatuses_APPLIED:  "applied",
	protobufs.RemoteConfigStatuses_RemoteConfigStatuses_APPLYING: "applying",
	protobufs.RemoteConfigStatuses_RemoteConfigStatuses_FAILED:   "failed",
}

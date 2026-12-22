package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// On Main, a change of the settings of the ingestors and the analyzers
// needs a right (docs/cluster.md#who-can-publish). The tool list shows a
// tool only when the user of proxy.username has the right for it. The proxy
// checks each call: the list is only a help for the agent.
const (
	rightSettings = "settings" // shared_storage.settings_editors
	rightTraffic  = "traffic"  // shared_storage.traffic_editors
)

// mainRights are the tools that need a right on Main.
var mainRights = map[string]string{
	"set_processors": rightSettings, "set_sampling": rightSettings, "set_limits": rightSettings,
	"set_clock_skew_settings": rightSettings, "set_duplicate_settings": rightSettings,
	"update_settings": rightSettings, "redact_pii": rightSettings,
	"add_blackhole": rightSettings, "update_destination": rightSettings, "delete_destination": rightSettings,
	"set_cluster_settings": rightSettings, "set_ingestor_settings": rightSettings,
	"set_analyzer_settings": rightSettings, "set_analyzer_overrides": rightSettings,
	"destination_action": rightTraffic, "update_receiver": rightTraffic, "receiver_action": rightTraffic,
	"reload_instance": rightTraffic,
}

const roleMain = "main"

// access is what the user of the proxy can do now.
type access struct {
	// Role is the role of the proxy; empty when the proxy did not tell it.
	Role string
	// Settings and Traffic are the rights on Main; both are true when Main
	// did not tell them.
	Settings, Traffic bool
}

// access asks the proxy for its role and the rights of the user.
func (s *Server) access(ctx context.Context) access {
	a := access{Role: s.role(ctx), Settings: true, Traffic: true}
	if a.Role != roleMain {
		return a
	}
	ctx, cancel := context.WithTimeout(ctx, roleWait)
	defer cancel()
	out, err := s.api.do(ctx, http.MethodGet, "/cluster/settings", nil)
	if err != nil {
		return a
	}
	var v struct {
		Editor        *bool `json:"editor"`
		TrafficEditor *bool `json:"traffic_editor"`
	}
	if json.Unmarshal(out, &v) == nil && v.Editor != nil && v.TrafficEditor != nil {
		a.Settings, a.Traffic = *v.Editor, *v.TrafficEditor
	}
	return a
}

// shows tells if the tool works for the user on this proxy.
func (a access) shows(t tool) bool {
	switch {
	case a.Role == "":
		return true
	case a.Role != roleMain:
		return area(t) != "cluster"
	}
	switch mainRights[t.name] {
	case rightSettings:
		return a.Settings
	case rightTraffic:
		return a.Traffic
	}
	return true
}

// listTools gives a client only the tools that work for it: no cluster
// tools on a standalone proxy, and on Main only the changes that the user
// can make.
func (s *Server) listTools(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		res, err := next(ctx, method, req)
		list, ok := res.(*mcp.ListToolsResult)
		if err != nil || !ok {
			return res, err
		}
		a, hidden := s.access(ctx), map[string]bool{}
		for _, t := range s.tools {
			hidden[t.name] = !a.shows(t)
		}
		out := *list
		out.Tools = slices.DeleteFunc(slices.Clone(list.Tools), func(t *mcp.Tool) bool { return hidden[t.Name] })
		return &out, nil
	}
}

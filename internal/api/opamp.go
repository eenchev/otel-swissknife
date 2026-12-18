package api

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/eenchev/otel-swissknife/internal/lint"
	"github.com/eenchev/otel-swissknife/internal/opamp"
)

// opampAgents is the agent list of the OpAMP server.
type opampAgents struct {
	// Enabled is false when the config has no opamp.listen.
	Enabled bool          `json:"enabled"`
	Address string        `json:"address,omitempty"`
	Agents  []opamp.Agent `json:"agents"`
}

// remoteConfigBody is a remote config for an agent.
type remoteConfigBody struct {
	// Config is the YAML text that the agent gets.
	Config string `json:"config"`
}

// opampRoutes are the routes of the OpAMP server.
func (s *Server) opampRoutes(h route) {
	h("GET /api/v1/opamp/agents", do("List the agents that connect over OpAMP", s.opampAgents))
	h("GET /api/v1/opamp/agents/{id}",
		do("Get one OpAMP agent with its effective config", s.opampAgent))
	h("PUT /api/v1/opamp/agents/{id}/config", withBody[remoteConfigBody](
		do("Send a remote config (YAML) to an OpAMP agent that accepts it. "+
			"A config with Collector lint errors gets 422", s.setRemoteConfig)))
	h("POST /api/v1/opamp/agents/{id}/restart",
		do("Ask an OpAMP agent that accepts restart commands to restart", s.restartAgent))
}

var errOpAMPOff = httpError{http.StatusNotFound, "the OpAMP server is off (set opamp.listen)"}

func (s *Server) opampAgents(*http.Request) (opampAgents, error) {
	if s.OpAMP == nil {
		return opampAgents{Agents: []opamp.Agent{}}, nil
	}
	return opampAgents{Enabled: true, Address: s.OpAMP.Addr(), Agents: s.OpAMP.Agents()}, nil
}

func (s *Server) opampAgent(r *http.Request) (opamp.Agent, error) {
	if s.OpAMP == nil {
		return opamp.Agent{}, errOpAMPOff
	}
	a, err := s.OpAMP.Agent(r.PathValue("id"))
	return a, opampErr(err)
}

func (s *Server) setRemoteConfig(r *http.Request) (opamp.Agent, error) {
	if s.OpAMP == nil {
		return opamp.Agent{}, errOpAMPOff
	}
	var b remoteConfigBody
	if err := decode(r, &b); err != nil {
		return opamp.Agent{}, err
	}
	// An unknown agent (404) or one without the capability (409) gets its
	// own error before the lint.
	if a, err := s.OpAMP.Agent(r.PathValue("id")); err != nil || !a.AcceptsRemoteConfig {
		_, err = s.OpAMP.SetRemoteConfig(r.PathValue("id"), b.Config)
		return opamp.Agent{}, opampErr(err)
	}
	if err := lintErrors(b.Config); err != nil {
		return opamp.Agent{}, err
	}
	a, err := s.OpAMP.SetRemoteConfig(r.PathValue("id"), b.Config)
	return a, opampErr(err)
}

// lintErrors refuses a config with Collector lint errors. Warnings do not
// stop the send.
func lintErrors(config string) error {
	var msgs []string
	for _, d := range lint.Lint(config) {
		if d.Severity == lint.Error {
			msgs = append(msgs, fmt.Sprintf("line %d: %s", d.Line, d.Message))
		}
	}
	if len(msgs) == 0 {
		return nil
	}
	msg := fmt.Sprintf("the config has %d lint errors, the proxy did not send it: %s",
		len(msgs), strings.Join(msgs, "; "))
	return httpError{http.StatusUnprocessableEntity, msg}
}

func (s *Server) restartAgent(r *http.Request) (opamp.Agent, error) {
	if s.OpAMP == nil {
		return opamp.Agent{}, errOpAMPOff
	}
	a, err := s.OpAMP.Restart(r.PathValue("id"))
	return a, opampErr(err)
}

// opampErr gives the errors of the OpAMP server their HTTP codes.
func opampErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, opamp.ErrNotFound):
		return httpError{http.StatusNotFound, err.Error()}
	case errors.Is(err, opamp.ErrNotAllowed):
		return httpError{http.StatusConflict, err.Error()}
	}
	return err
}

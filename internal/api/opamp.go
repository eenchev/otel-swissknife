package api

import (
	"errors"
	"net/http"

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
		do("Send a remote config (YAML) to an OpAMP agent that accepts it", s.setRemoteConfig)))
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
	a, err := s.OpAMP.SetRemoteConfig(r.PathValue("id"), b.Config)
	return a, opampErr(err)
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

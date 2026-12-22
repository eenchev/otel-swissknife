package main

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/opampclient"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

// remote is the last config of the OpAMP server that this program applied
// (docs/opamp-client.md). A standalone process keeps it in
// storage.data_dir, Main in the shared storage.
type remote struct {
	store opampclient.Store
	state opampclient.State
	set   config.DesiredSettings
	// ok is false when the kept config does not work any more.
	ok bool
}

// loadRemote reads the kept config; nil when opamp.client is off. It also
// returns the config to start with: cfg with the kept config on top, thus
// no request passes without, for example, a redaction step of the server.
func loadRemote(cfg *config.Config, id storage.Identity, shared objstore.Store) (*remote, *config.Config, error) {
	if !cfg.OpAMP.Client.Enabled {
		return nil, cfg, nil
	}
	r := &remote{store: opampclient.NewFileStore(cfg.Storage.DataDir)}
	var err error
	if shared != nil {
		if r.store, err = opampclient.NewSharedStore(shared, id.Tenant); err != nil {
			return nil, nil, err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), openTimeout)
	defer cancel()
	if r.state, err = opampclient.Load(ctx, r.store); err != nil {
		return nil, nil, err
	}
	run := cfg
	if r.set, err = r.state.Settings(); err == nil && !cfg.Runtime.Distributed() {
		run, err = config.ApplyDesired(cfg, cfg.Runtime.Role, r.set, config.DesiredSettings{})
	}
	if err != nil {
		slog.Error("opamp client: the last remote config does not work any more; the config file applies until the "+
			"server sends a config", "err", err)
		r.set = config.DesiredSettings{}
		return r, cfg, nil
	}
	r.ok = true
	return r, run, nil
}

// startOpAMPClient starts the client, after the API: a config of the
// server uses the same path as a change in the UI.
func (a *proc) startOpAMPClient(cfg *config.Config, id storage.Identity, r *remote) error {
	if r == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), openTimeout)
	defer cancel()
	inSync, err := a.restoreRemote(ctx, r)
	if err != nil {
		return fmt.Errorf("opamp.client: %w", err)
	}
	apply := func(_ context.Context, set config.DesiredSettings) error {
		return a.core.ApplyRemote(set) //nolint:contextcheck // a listener stops with its own timeout
	}
	if a.role == config.RoleMain {
		apply = a.api.PublishRemote
	}
	c, err := opampclient.Start(opampclient.Settings{
		OpAMPClient: cfg.OpAMP.Client, Version: version, Role: a.role, Instance: id.Ingestor,
		Apply: apply, Effective: a.api.EffectiveConfig, Ready: a.core.Ready,
		Store: r.store, State: r.state, InSync: inSync,
	})
	if err != nil {
		return err
	}
	a.opampClient.Store(c)
	return nil
}

// restoreRemote puts the kept config in force again, with its sections
// read-only. It tells whether the process runs it: then the server does
// not have to send it again.
func (a *proc) restoreRemote(ctx context.Context, r *remote) (bool, error) {
	if !r.ok || r.state.Hash == "" {
		return false, nil
	}
	inSync := true
	if a.role == config.RoleMain {
		var err error
		if inSync, err = a.api.PublishedInSync(ctx, r.set); err != nil {
			return false, err
		}
	}
	return inSync, a.core.ApplyRemote(r.set) //nolint:contextcheck // a listener stops with its own timeout
}

// opampClientStop is the longest wait for the goodbye to the server.
const opampClientStop = 3 * time.Second

func (a *proc) stopOpAMPClient() {
	c := a.opampClient.Load()
	if c == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), opampClientStop)
	defer cancel()
	c.Stop(ctx)
}

package opampclient

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/google/uuid"
	"github.com/open-telemetry/opamp-go/client/types"

	"github.com/eenchev/otel-swissknife/internal/config"
	"github.com/eenchev/otel-swissknife/internal/objstore"
)

// State is what the client keeps over a restart and over a change of the
// leader: the identity of the agent and the last config that it applied.
type State struct {
	// UID is the instance uid (a UUID).
	UID string `json:"instance_uid"`
	// Hash (hexadecimal) and Config are the last applied remote config.
	Hash   string `json:"config_hash,omitempty"`
	Config string `json:"config,omitempty"`
}

// Settings are the settings of the last applied config.
func (s State) Settings() (config.DesiredSettings, error) {
	return config.ParseRemote([]byte(s.Config))
}

// Store keeps the State. Load gives an empty State when there is none.
type Store interface {
	Load(ctx context.Context) (State, error)
	Save(ctx context.Context, s State) error
}

// Load reads the state, and makes the identity at the first start.
func Load(ctx context.Context, st Store) (State, error) {
	s, err := st.Load(ctx)
	if err != nil {
		return State{}, fmt.Errorf("opamp.client: read the state: %w", err)
	}
	if s.UID != "" {
		return s, nil
	}
	id, err := uuid.NewV7()
	if err != nil {
		return State{}, err
	}
	s.UID = id.String()
	if err := st.Save(ctx, s); err != nil {
		return State{}, fmt.Errorf("opamp.client: save the state: %w", err)
	}
	return s, nil
}

// stateFile is the file of FileStore in storage.data_dir.
const stateFile = "opamp-client.json"

// NewFileStore keeps the state in dir (storage.data_dir). Without dir, it
// keeps the state in memory.
func NewFileStore(dir string) Store {
	if dir == "" {
		return &memStore{}
	}
	return fileStore(filepath.Join(dir, stateFile))
}

type fileStore string

func (f fileStore) Load(context.Context) (State, error) {
	b, err := os.ReadFile(string(f))
	if errors.Is(err, os.ErrNotExist) {
		return State{}, nil
	}
	if err != nil {
		return State{}, err
	}
	return decode(string(f), b)
}

func (f fileStore) Save(_ context.Context, s State) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(string(f)), 0o750); err != nil {
		return err
	}
	tmp := string(f) + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, string(f))
}

type memStore struct {
	mu sync.Mutex
	s  State
}

func (m *memStore) Load(context.Context) (State, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.s, nil
}

func (m *memStore) Save(_ context.Context, s State) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.s = s
	return nil
}

// sharedStore keeps the state of Main in the shared storage: the next
// leader is the same agent. Only the leader writes it.
type sharedStore struct {
	st  objstore.Store
	key string
}

// NewSharedStore keeps the state of the setup of tenant in st.
func NewSharedStore(st objstore.Store, tenant string) (Store, error) {
	if err := objstore.CheckPart("tenant", tenant); err != nil {
		return nil, err
	}
	return sharedStore{st, "opamp/v1/" + tenant + "/client.json"}, nil
}

// maxState is the largest stored state: a config of 1 MiB as JSON text.
const maxState = 8 << 20

func (s sharedStore) Load(ctx context.Context) (State, error) {
	b, _, err := s.st.Get(ctx, s.key, maxState)
	if errors.Is(err, objstore.ErrNotFound) {
		return State{}, nil
	}
	if err != nil {
		return State{}, err
	}
	return decode(s.key, b)
}

func (s sharedStore) Save(ctx context.Context, v State) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = s.st.Put(ctx, s.key, b)
	return err
}

func decode(name string, b []byte) (State, error) {
	var s State
	if err := json.Unmarshal(b, &s); err != nil {
		return State{}, fmt.Errorf("%s: %w", name, err)
	}
	return s, nil
}

func parseUID(s string) (types.InstanceUid, error) {
	var out types.InstanceUid
	b, err := hex.DecodeString(strings.ReplaceAll(s, "-", ""))
	if err != nil {
		return out, err
	}
	if len(b) != len(out) {
		return out, fmt.Errorf("%q is not a UUID", s)
	}
	copy(out[:], b)
	return out, nil
}

func formatUID(b []byte) string {
	id, _ := uuid.FromBytes(b) // the caller checked the length
	return id.String()
}

package storage

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// DefaultTenant is the tenant of all data. There is one tenant for now.
const DefaultTenant = "default"

// Part names the partition of one writer in a capture: the ingestor (the
// instance) and the start (boot) of its process. The zero Part is the
// data without partitions: the layout before partitions, or a SQLite
// database from before the migration.
type Part struct {
	Ingestor string `json:"ingestor_id,omitempty"`
	Boot     string `json:"boot_id,omitempty"`
}

// IsZero reports whether p is the data without partitions.
func (p Part) IsZero() bool { return p == Part{} }

// String is "<ingestor>/<boot>", or "legacy" for the zero Part.
func (p Part) String() string {
	if p.IsZero() {
		return "legacy"
	}
	return p.Ingestor + "/" + p.Boot
}

// Identity identifies the data of one process: the tenant, the instance
// (ingestor) and its boot. A record is unique by its identity, its
// capture id and its sequence number. The sequence number alone is
// unique only in one boot of one instance.
type Identity struct {
	Tenant string `json:"tenant_id"`
	Part
}

// idPattern is the form of an instance id and a boot id: one part of a
// store key.
var idPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// CheckInstanceID refuses an id that cannot be a part of a store key.
func CheckInstanceID(id string) error {
	if !idPattern.MatchString(id) {
		return fmt.Errorf("storage.instance_id %q: use 1 to 64 letters, digits, - or _", id)
	}
	return nil
}

func (p Part) check() error {
	if !idPattern.MatchString(p.Ingestor) || !idPattern.MatchString(p.Boot) {
		return fmt.Errorf("partition %q: ingestor and boot ids must be 1 to 64 letters, digits, - or _", p.String())
	}
	return nil
}

// instanceFile keeps the generated instance id in the data directory.
const instanceFile = "instance-id"

// NewIdentity returns the identity of this process. instanceID is
// storage.instance_id. When it is empty, the id comes from
// <dataDir>/instance-id, which the first start writes; without dataDir,
// each start makes a new id. The boot id is new at each call.
func NewIdentity(instanceID, dataDir string) (Identity, error) {
	if instanceID == "" {
		var err error
		if instanceID, err = storedInstanceID(dataDir); err != nil {
			return Identity{}, err
		}
	}
	if err := CheckInstanceID(instanceID); err != nil {
		return Identity{}, err
	}
	return Identity{Tenant: DefaultTenant, Part: Part{Ingestor: instanceID, Boot: newBootID(time.Now())}}, nil
}

// storedInstanceID reads the id in dataDir, or makes and writes one.
func storedInstanceID(dataDir string) (string, error) {
	if dataDir == "" {
		return "osk-" + randomHex(6), nil
	}
	path := filepath.Join(dataDir, instanceFile)
	b, err := os.ReadFile(path)
	if err == nil {
		id := strings.TrimSpace(string(b))
		if err := CheckInstanceID(id); err != nil {
			return "", fmt.Errorf("%s: %w", path, err)
		}
		return id, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	id := "osk-" + randomHex(6)
	if err := os.MkdirAll(dataDir, 0o750); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, []byte(id+"\n"), 0o600); err != nil {
		return "", err
	}
	return id, nil
}

// newBootID is the UTC start time and a random part: boot ids sort in
// the order of the starts.
func newBootID(t time.Time) string {
	return t.UTC().Format(bootLayout) + "-" + randomHex(3)
}

const bootLayout = "20060102T150405Z"

// bootTime is the start time in a boot id; zero for another id.
func bootTime(boot string) time.Time {
	at, _, _ := strings.Cut(boot, "-")
	t, _ := time.Parse(bootLayout, at)
	return t
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b) // never fails (crypto/rand)
	return hex.EncodeToString(b)
}

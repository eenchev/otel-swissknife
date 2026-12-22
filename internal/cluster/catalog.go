package cluster

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"time"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/objstore"
)

// CatalogVersion is the schema version of the shared capture catalog.
const CatalogVersion = 1

// maxCatalog is the largest catalog object.
const maxCatalog = 4 << 20

// Catalog is the set of capture definitions that Main owns. Main writes
// it to the shared storage; each analyzer applies it. Revision goes up by
// one at each change.
type Catalog struct {
	Version     int                  `json:"version"`
	Revision    uint64               `json:"revision"`
	Updated     time.Time            `json:"updated"`
	Definitions []capture.Definition `json:"definitions"`
}

func catalogKey(tenant string) string { return "defs/v1/" + tenant + "/captures.json" }

// Catalogs reads and writes the catalog of one tenant.
type Catalogs struct {
	st     objstore.Store
	tenant string
	etag   string
	last   Catalog
}

// NewCatalogs returns the catalog store of tenant.
func NewCatalogs(st objstore.Store, tenant string) (*Catalogs, error) {
	if err := objstore.CheckPart("tenant", tenant); err != nil {
		return nil, err
	}
	return &Catalogs{st: st, tenant: tenant}, nil
}

// Read returns the stored catalog; changed is false when it is the same
// object as at the last Read. No catalog yet is revision 0.
func (c *Catalogs) Read(ctx context.Context) (Catalog, bool, error) {
	data, o, err := c.st.Get(ctx, catalogKey(c.tenant), maxCatalog)
	if errors.Is(err, objstore.ErrNotFound) {
		c.etag = ""
		return Catalog{Version: CatalogVersion}, false, nil
	}
	if err != nil {
		return Catalog{}, false, err
	}
	if o.ETag != "" && o.ETag == c.etag {
		return c.last, false, nil
	}
	var cat Catalog
	if err := json.Unmarshal(data, &cat); err != nil {
		return Catalog{}, false, fmt.Errorf("catalog: %w", err)
	}
	if cat.Version != CatalogVersion {
		return Catalog{}, false, fmt.Errorf("catalog: version %d, this reader knows %d", cat.Version, CatalogVersion)
	}
	c.etag, c.last = o.ETag, cat
	return cat, true, nil
}

// Publish writes defs as the next revision, unless the stored catalog
// has the same definitions. Only Main publishes. It returns the stored
// revision.
func (c *Catalogs) Publish(ctx context.Context, defs []capture.Definition, now time.Time) (uint64, error) {
	cur, _, err := c.Read(ctx)
	if err != nil {
		return 0, err
	}
	if defs == nil {
		defs = []capture.Definition{}
	}
	if cur.Revision > 0 && reflect.DeepEqual(normalized(cur.Definitions), normalized(defs)) {
		return cur.Revision, nil
	}
	next := Catalog{Version: CatalogVersion, Revision: cur.Revision + 1, Updated: now.UTC(), Definitions: defs}
	data, err := json.Marshal(next)
	if err != nil {
		return 0, err
	}
	if len(data) > maxCatalog {
		return 0, fmt.Errorf("catalog: %d bytes, the limit is %d", len(data), maxCatalog)
	}
	// Only over the revision that it read: a Main that does not lead any
	// more cannot overwrite the catalog of the new leader.
	if c.etag == "" {
		_, err = c.st.Create(ctx, catalogKey(c.tenant), data)
	} else {
		_, err = c.st.Replace(ctx, catalogKey(c.tenant), data, c.etag)
	}
	if err != nil {
		return 0, fmt.Errorf("catalog: %w", err)
	}
	return next.Revision, nil
}

// normalized is defs after a JSON round trip, to compare them.
func normalized(defs []capture.Definition) []capture.Definition {
	b, err := json.Marshal(defs)
	if err != nil {
		return nil
	}
	var out []capture.Definition
	_ = json.Unmarshal(b, &out)
	return out
}

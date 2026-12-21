package cluster

import (
	"context"
	"errors"
	"strings"

	"github.com/eenchev/otel-swissknife/internal/objstore"
	"github.com/eenchev/otel-swissknife/internal/storage"
)

// CaptureBlobs is the capture store of the distributed roles in the
// shared storage: captures/v1/<tenant>/, apart from the ingress archive
// (docs/roles.md#capture-store). Each analyzer writes only its own
// partitions; Main reads them.
func CaptureBlobs(st objstore.Store, tenant string) (storage.Blobs, error) {
	if err := objstore.CheckPart("tenant", tenant); err != nil {
		return nil, err
	}
	return prefixed{st: st, prefix: "captures/v1/" + tenant + "/"}, nil
}

// StatsBlobs is the stats history of one instance in the shared storage:
// stats/v1/<tenant>/<role>/<instance>/. The role in the key lets Main
// read the traffic of the ingestors only (an analyzer counts the same
// items again).
func StatsBlobs(st objstore.Store, tenant, role, instance string) (storage.Blobs, error) {
	for _, p := range [][2]string{{"tenant", tenant}, {"role", role}, {"instance", instance}} {
		if err := objstore.CheckPart(p[0], p[1]); err != nil {
			return nil, err
		}
	}
	return prefixed{st: st, prefix: StatsPrefix(tenant, role) + instance + "/"}, nil
}

// StatsPrefix is the key prefix of the stats histories of one role.
func StatsPrefix(tenant, role string) string {
	return "stats/v1/" + tenant + "/" + role + "/"
}

// prefixed keeps the blobs under prefix in st.
type prefixed struct {
	st     objstore.Store
	prefix string
}

func (p prefixed) Put(ctx context.Context, key string, data []byte) error {
	_, err := p.st.Put(ctx, p.prefix+key, data)
	return err
}

func (p prefixed) Get(ctx context.Context, key string, maxBytes int64) ([]byte, error) {
	data, _, err := p.st.Get(ctx, p.prefix+key, maxBytes)
	switch {
	case errors.Is(err, objstore.ErrNotFound):
		return nil, storage.ErrNoBlob
	case errors.Is(err, objstore.ErrTooLarge):
		return nil, storage.ErrTooLarge
	}
	return data, err
}

func (p prefixed) Delete(ctx context.Context, key string) error {
	return p.st.Delete(ctx, p.prefix+key)
}

// listPage is the page size of List.
const listPage = 1000

func (p prefixed) List(ctx context.Context, prefix string) ([]storage.Blob, error) {
	var out []storage.Blob
	after := ""
	for {
		objs, err := p.st.List(ctx, p.prefix+prefix, after, listPage)
		if err != nil {
			return out, err
		}
		for _, o := range objs {
			out = append(out, storage.Blob{Key: strings.TrimPrefix(o.Key, p.prefix), Size: o.Size, Modified: o.Modified})
		}
		if len(objs) < listPage {
			return out, nil
		}
		after = objs[len(objs)-1].Key
	}
}

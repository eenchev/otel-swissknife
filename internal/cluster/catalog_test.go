package cluster

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/eenchev/otel-swissknife/internal/capture"
	"github.com/eenchev/otel-swissknife/internal/model"
)

func TestCatalogPublishRead(t *testing.T) {
	ctx := context.Background()
	st := store(t)
	main, err := NewCatalogs(st, "default")
	if err != nil {
		t.Fatal(err)
	}
	an, _ := NewCatalogs(st, "default")
	if cat, changed, err := an.Read(ctx); err != nil || changed || cat.Revision != 0 {
		t.Fatalf("no catalog: %+v %v %v, want revision 0", cat, changed, err)
	}
	if rev, err := main.Publish(ctx, nil, time.Now()); err != nil || rev != 1 {
		t.Fatalf("first publish = %d %v, want revision 1 (an empty catalog)", rev, err)
	}
	defs := []capture.Definition{{ID: "a", Name: "a", Signal: model.Traces, Version: 1}}
	if rev, _ := main.Publish(ctx, defs, time.Now()); rev != 2 {
		t.Fatalf("revision = %d, want 2", rev)
	}
	if rev, _ := main.Publish(ctx, defs, time.Now()); rev != 2 {
		t.Fatalf("the same definitions made revision %d", rev)
	}
	cat, changed, err := an.Read(ctx)
	if err != nil || !changed || cat.Revision != 2 || len(cat.Definitions) != 1 || cat.Definitions[0].ID != "a" {
		t.Fatalf("read = %+v %v %v", cat, changed, err)
	}
	if again, changed, _ := an.Read(ctx); changed || again.Revision != 2 {
		t.Errorf("a second read of the same object: changed %v, revision %d", changed, again.Revision)
	}
}

func TestCatalogRefusals(t *testing.T) {
	ctx := context.Background()
	if _, err := NewCatalogs(store(t), "../x"); err == nil {
		t.Error("a bad tenant was accepted")
	}
	st := store(t)
	c, _ := NewCatalogs(st, "default")
	for body, want := range map[string]string{`{"version":9}`: "version 9", `{`: "catalog"} {
		if _, err := st.Put(ctx, catalogKey("default"), []byte(body)); err != nil {
			t.Fatal(err)
		}
		if _, _, err := c.Read(ctx); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("read %s: %v, want %q", body, err, want)
		}
		if _, err := c.Publish(ctx, nil, time.Now()); err == nil {
			t.Errorf("publish over %s: no error", body)
		}
	}
	_ = st.Delete(ctx, catalogKey("default"))
	big := []capture.Definition{{ID: "a", Name: strings.Repeat("x", maxCatalog), Signal: model.Traces}}
	if _, err := c.Publish(ctx, big, time.Now()); err == nil {
		t.Error("a catalog over the limit was written")
	}
}

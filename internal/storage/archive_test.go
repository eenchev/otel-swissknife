package storage

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"
)

func TestOpenArchiveErrors(t *testing.T) {
	for _, c := range []struct {
		typ, dir string
		s3       *S3Config
	}{{"file", "", nil}, {TypeS3, "", nil}, {"ftp", "x", nil}} {
		if _, err := OpenArchive(c.typ, c.dir, c.s3); err == nil {
			t.Errorf("%s %q: no error", c.typ, c.dir)
		}
	}
}

// The archive writes, lists, reads and expires objects in a folder and in
// a bucket.
func TestArchive(t *testing.T) {
	backend := s3mem.New()
	srv := httptest.NewServer(gofakes3.New(backend).Server())
	t.Cleanup(srv.Close)
	if err := backend.CreateBucket("osk"); err != nil {
		t.Fatal(err)
	}
	s3 := &S3Config{
		Endpoint: srv.URL, Bucket: "osk", Prefix: "p/", AccessKey: "k", SecretKey: "s",
		PathStyle: true, Region: "us-east-1",
	}
	for typ, dir := range map[string]string{"file": t.TempDir(), TypeS3: ""} {
		t.Run(typ, func(t *testing.T) {
			a, err := OpenArchive(typ, dir, s3)
			if err != nil {
				t.Fatal(err)
			}
			if err := a.Put("v1/t/a.events", []byte("data")); err != nil {
				t.Fatal(err)
			}
			objs, err := a.List("v1/")
			if err != nil || len(objs) != 1 || objs[0].Key != "v1/t/a.events" || objs[0].Size != 4 {
				t.Fatalf("list %+v %v", objs, err)
			}
			if b, err := a.Get("v1/t/a.events", 100); err != nil || string(b) != "data" {
				t.Fatalf("get %q %v", b, err)
			}
			if n, err := a.Expire(time.Hour, time.Now()); err != nil || n != 0 {
				t.Fatalf("expire new: %d %v", n, err)
			}
			if n, err := a.Expire(time.Hour, time.Now().Add(2*time.Hour)); err != nil || n != 1 {
				t.Fatalf("expire old: %d %v", n, err)
			}
			if objs, _ := a.List(""); len(objs) != 0 {
				t.Fatalf("left %+v", objs)
			}
		})
	}
}

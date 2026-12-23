package config

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/eenchev/otel-swissknife/internal/storage"
)

func TestStorageIdentity(t *testing.T) {
	for endpoint, want := range map[string]string{
		"":                                   "s3.amazonaws.com",
		"minio:9000":                         "minio:9000",
		"http://minio.local:9000/":           "minio.local:9000",
		"https://HIDE:HIDE@s3.host/":         "s3.host",
		"HIDE:HIDE@s3.host:9000":             "s3.host:9000",
		"https://s3.host/HIDE?sig=HIDE#HIDE": "s3.host",
		"https://HIDE:%HIDE@s3.host":         "",
	} {
		s := SharedStorage{Type: "s3", Encryption: storage.Encryption{Key: "HIDE", PreviousKeys: []string{"HIDE"}}, S3: &storage.S3Config{
			Endpoint: endpoint, Bucket: "b", Prefix: "osk/", Region: "eu-west-1", AccessKey: "HIDE", SecretKey: "HIDE", SSEKMSKeyID: "HIDE",
		}}
		got := s.Identity()
		if (got != StorageIdentity{Type: "s3", Bucket: "b", Prefix: "osk/", Region: "eu-west-1", Endpoint: want}) {
			t.Errorf("%q: %+v", endpoint, got)
		}
		if data, err := json.Marshal(got); err != nil || strings.Contains(string(data), "HIDE") {
			t.Errorf("%q leaks a secret: %s %v", endpoint, data, err)
		}
	}
	if got := (SharedStorage{Type: "file", Dir: "/data"}).Identity(); got != (StorageIdentity{Type: "file", Dir: "/data"}) {
		t.Errorf("file: %+v", got)
	}
}

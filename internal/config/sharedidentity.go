package config

import (
	"net/url"
	"strings"
)

// StorageIdentity tells one shared storage from another. It has no
// credentials: only these fields go to the API and the UI.
type StorageIdentity struct {
	Type string `json:"type"` // s3 | file
	// Bucket, Prefix, Region and Endpoint are of type s3.
	Bucket string `json:"bucket,omitempty"`
	Prefix string `json:"prefix,omitempty"`
	Region string `json:"region,omitempty"`
	// Endpoint is the host[:port] only, never the user, the path or the
	// query of a URL.
	Endpoint string `json:"endpoint,omitempty"`
	// Dir is the folder of type file.
	Dir string `json:"dir,omitempty"`
}

// Identity is the identity of the shared storage.
func (s SharedStorage) Identity() StorageIdentity {
	if s.Type != "s3" || s.S3 == nil {
		return StorageIdentity{Type: s.Type, Dir: s.Dir}
	}
	return StorageIdentity{
		Type: s.Type, Bucket: s.S3.Bucket, Prefix: s.S3.Prefix, Region: s.S3.Region,
		Endpoint: endpointHost(s.S3.Endpoint),
	}
}

// endpointHost is the host[:port] of an S3 endpoint (host[:port] or a
// URL). An endpoint that it cannot parse gives "", because it can have a
// password.
func endpointHost(endpoint string) string {
	if endpoint == "" {
		return "s3.amazonaws.com"
	}
	if !strings.Contains(endpoint, "://") {
		endpoint = "//" + endpoint
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		return ""
	}
	return u.Host
}

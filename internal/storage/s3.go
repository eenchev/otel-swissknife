package storage

import (
	"bytes"
	"context"
	"net/url"
	"strings"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// S3Config is an S3-compatible bucket (AWS S3, MinIO, Ceph, R2, GCS
// interoperability and others).
type S3Config struct {
	// Endpoint is host[:port], or a URL; the default is s3.amazonaws.com.
	Endpoint string `yaml:"endpoint,omitempty" json:"endpoint,omitempty"`
	Bucket   string `yaml:"bucket" json:"bucket"`
	// Prefix is put before the object names, for example "osk/".
	Prefix string `yaml:"prefix,omitempty" json:"prefix,omitempty"`
	Region string `yaml:"region,omitempty" json:"region,omitempty"`
	// AccessKey and SecretKey: when empty, the AWS_* or MINIO_*
	// environment variables, or the instance (IAM) role, are used.
	AccessKey string `yaml:"access_key,omitempty" json:"access_key,omitempty"`
	SecretKey string `yaml:"secret_key,omitempty" json:"secret_key,omitempty"`
	// Insecure uses http:// instead of https://.
	Insecure bool `yaml:"insecure,omitempty" json:"insecure,omitempty"`
	// PathStyle puts the bucket in the path, not in the host name (most
	// self-hosted servers need it).
	PathStyle bool `yaml:"path_style,omitempty" json:"path_style,omitempty"`
}

// s3Blobs keeps the blobs as objects <prefix><sub><key> in a bucket:
// sub is captures/ or history/.
type s3Blobs struct {
	c      *minio.Client
	bucket string
	prefix string
}

// s3Timeout bounds one bucket call.
const s3Timeout = time.Minute

// OpenS3 connects to the bucket; the store writes the partition of w. It
// does not make the bucket.
func OpenS3(cfg S3Config, w Identity) (*Segments, error) {
	b, err := newS3Blobs(cfg, "captures/")
	if err != nil {
		return nil, err
	}
	return newSegments(b, TypeS3, w), nil
}

// newS3Blobs keeps the blobs under <prefix><sub> in the bucket.
func newS3Blobs(cfg S3Config, sub string) (*s3Blobs, error) {
	c, err := S3Client(cfg)
	if err != nil {
		return nil, err
	}
	return &s3Blobs{c: c, bucket: cfg.Bucket, prefix: cfg.Prefix + sub}, nil
}

// S3Client connects to the S3-compatible server of cfg. It does not make
// the bucket.
func S3Client(cfg S3Config) (*minio.Client, error) {
	endpoint, secure := cfg.Endpoint, !cfg.Insecure
	if endpoint == "" {
		endpoint = "s3.amazonaws.com"
	}
	if u, err := url.Parse(endpoint); err == nil && u.Host != "" {
		endpoint, secure = u.Host, u.Scheme == "https"
	}
	creds := credentials.NewChainCredentials([]credentials.Provider{
		&credentials.EnvAWS{}, &credentials.EnvMinio{}, &credentials.IAM{},
	})
	if cfg.AccessKey != "" {
		creds = credentials.NewStaticV4(cfg.AccessKey, cfg.SecretKey, "")
	}
	opts := &minio.Options{Creds: creds, Secure: secure, Region: cfg.Region}
	if cfg.PathStyle {
		opts.BucketLookup = minio.BucketLookupPath
	}
	return minio.New(endpoint, opts)
}

func (s *s3Blobs) put(key string, data []byte) error {
	ctx, cancel := context.WithTimeout(context.Background(), s3Timeout)
	defer cancel()
	_, err := s.c.PutObject(ctx, s.bucket, s.prefix+key, bytes.NewReader(data), int64(len(data)),
		minio.PutObjectOptions{ContentType: "application/octet-stream"})
	return err
}

func (s *s3Blobs) get(key string, maxBytes int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), s3Timeout)
	defer cancel()
	o, err := s.c.GetObject(ctx, s.bucket, s.prefix+key, minio.GetObjectOptions{})
	if err != nil {
		return nil, err
	}
	defer o.Close()
	size := int64(-1)
	if st, err := o.Stat(); err == nil {
		size = st.Size
	} else if minio.ToErrorResponse(err).Code == "NoSuchKey" {
		return nil, errNoBlob
	}
	return readCapped(o, size, maxBytes)
}

func (s *s3Blobs) del(key string) error {
	ctx, cancel := context.WithTimeout(context.Background(), s3Timeout)
	defer cancel()
	err := s.c.RemoveObject(ctx, s.bucket, s.prefix+key, minio.RemoveObjectOptions{})
	if minio.ToErrorResponse(err).Code == "NoSuchKey" {
		return nil
	}
	return err
}

func (s *s3Blobs) list(prefix string) ([]blob, error) {
	ctx, cancel := context.WithTimeout(context.Background(), s3Timeout)
	defer cancel()
	var out []blob
	for obj := range s.c.ListObjects(ctx, s.bucket, minio.ListObjectsOptions{Prefix: s.prefix + prefix, Recursive: true}) {
		if obj.Err != nil {
			return nil, obj.Err
		}
		out = append(out, blob{key: strings.TrimPrefix(obj.Key, s.prefix), size: obj.Size, mod: obj.LastModified})
	}
	return out, nil
}

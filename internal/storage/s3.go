package storage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"path"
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

// S3 keeps each capture as one object, <prefix>captures/<id>.json, in the
// file format.
type S3 struct {
	c      *minio.Client
	bucket string
	prefix string
	max    int64 // the read cap of one object
}

const s3Timeout = time.Minute

// OpenS3 connects to the bucket. It does not make the bucket.
func OpenS3(cfg S3Config) (*S3, error) {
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
	c, err := minio.New(endpoint, opts)
	if err != nil {
		return nil, err
	}
	return &S3{c: c, bucket: cfg.Bucket, prefix: cfg.Prefix + "captures/", max: DefaultMaxObject}, nil
}

func (s *S3) key(id string) string { return s.prefix + id + ".json" }

// Save uploads the capture object.
func (s *S3) Save(c Capture) error {
	data, err := Encode(c)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), s3Timeout)
	defer cancel()
	_, err = s.c.PutObject(ctx, s.bucket, s.key(c.ID), bytes.NewReader(data), int64(len(data)),
		minio.PutObjectOptions{ContentType: "application/json"})
	return err
}

// Load downloads every capture object.
func (s *S3) Load() ([]Capture, error) {
	ctx, cancel := context.WithTimeout(context.Background(), s3Timeout)
	defer cancel()
	var out []Capture
	var errs []error
	for obj := range s.c.ListObjects(ctx, s.bucket, minio.ListObjectsOptions{Prefix: s.prefix}) {
		if obj.Err != nil {
			return nil, obj.Err
		}
		if !strings.HasSuffix(obj.Key, ".json") {
			continue
		}
		if obj.Size > s.max { // skip it without a download
			errs = append(errs, fmt.Errorf("%s: %w: %d bytes, cap %d", obj.Key, ErrTooLarge, obj.Size, s.max))
			continue
		}
		c, err := s.load(ctx, obj.Key)
		if errors.Is(err, ErrTooLarge) {
			errs = append(errs, fmt.Errorf("%s: %w", obj.Key, err))
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, errors.Join(errs...)
}

func (s *S3) load(ctx context.Context, key string) (Capture, error) {
	o, err := s.c.GetObject(ctx, s.bucket, key, minio.GetObjectOptions{})
	if err != nil {
		return Capture{}, err
	}
	defer o.Close()
	size := int64(-1)
	if st, err := o.Stat(); err == nil {
		size = st.Size
	} else if minio.ToErrorResponse(err).Code == "NoSuchKey" {
		return Capture{}, err
	}
	data, err := readCapped(o, size, s.max)
	if err != nil {
		return Capture{}, err
	}
	return Decode(strings.TrimSuffix(path.Base(key), ".json"), data)
}

// Get downloads one capture object.
func (s *S3) Get(id string) (Capture, error) {
	ctx, cancel := context.WithTimeout(context.Background(), s3Timeout)
	defer cancel()
	c, err := s.load(ctx, s.key(id))
	if minio.ToErrorResponse(err).Code == "NoSuchKey" {
		return c, ErrNotFound
	}
	return c, err
}

// Delete removes the capture object.
func (s *S3) Delete(id string) error {
	ctx, cancel := context.WithTimeout(context.Background(), s3Timeout)
	defer cancel()
	err := s.c.RemoveObject(ctx, s.bucket, s.key(id), minio.RemoveObjectOptions{})
	if minio.ToErrorResponse(err).Code == "NoSuchKey" {
		return nil
	}
	return err
}

// Close does nothing.
func (*S3) Close() error { return nil }

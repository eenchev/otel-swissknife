package storage

import (
	"bytes"
	"context"
	"crypto/md5" //nolint:gosec // see S3Put
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"github.com/minio/minio-go/v7/pkg/encrypt"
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
	// SSE asks the server to encrypt each object: AES256 (SSE-S3) or
	// aws:kms (SSE-KMS, with SSEKMSKeyID or the default key of the
	// bucket). Empty: the default encryption of the bucket.
	SSE string `yaml:"sse,omitempty" json:"sse,omitempty"`
	// SSEKMSKeyID is the KMS key of SSE aws:kms.
	SSEKMSKeyID string `yaml:"sse_kms_key_id,omitempty" json:"sse_kms_key_id,omitempty"`
}

// SSE types of S3Config.SSE.
const (
	SSES3  = "AES256"
	SSEKMS = "aws:kms"
)

// ServerSide is the server-side encryption of the puts; nil for the
// default of the bucket.
func (c S3Config) ServerSide() (encrypt.ServerSide, error) {
	switch c.SSE {
	case "":
		if c.SSEKMSKeyID != "" {
			return nil, errors.New("s3.sse_kms_key_id needs s3.sse: aws:kms")
		}
		return nil, nil //nolint:nilnil // the bucket default
	case SSES3:
		if c.SSEKMSKeyID != "" {
			return nil, errors.New("s3.sse_kms_key_id needs s3.sse: aws:kms")
		}
		return encrypt.NewSSE(), nil
	case SSEKMS:
		return encrypt.NewSSEKMS(c.SSEKMSKeyID, nil)
	}
	return nil, fmt.Errorf("s3.sse must be AES256 or aws:kms, got %q", c.SSE)
}

// s3Blobs keeps the blobs as objects <prefix><sub><key> in a bucket:
// sub is captures/ or history/.
type s3Blobs struct {
	c      *minio.Client
	bucket string
	prefix string
	sse    encrypt.ServerSide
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
	sse, err := cfg.ServerSide()
	if err != nil {
		return nil, err
	}
	c, err := S3Client(cfg)
	if err != nil {
		return nil, err
	}
	return &s3Blobs{c: c, bucket: cfg.Bucket, prefix: cfg.Prefix + sub, sse: sse}, nil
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
	tr, err := minio.DefaultTransport(secure)
	if err != nil {
		return nil, err
	}
	// The distributed roles make many calls at the same time. With the
	// default of 16, most of them would open a new connection.
	tr.MaxIdleConnsPerHost = 128
	opts := &minio.Options{Creds: creds, Secure: secure, Region: cfg.Region, Transport: tr}
	if cfg.PathStyle {
		opts.BucketLookup = minio.BucketLookupPath
	}
	return minio.New(endpoint, opts)
}

// S3Get opens an object with one request. Client.GetObject needs two for a
// complete read (HEAD, then GET), and fails when the object changes between
// them.
func S3Get(ctx context.Context, c *minio.Client, bucket, key string) (io.ReadCloser, minio.ObjectInfo, error) {
	r, st, _, err := minio.Core{Client: c}.GetObject(ctx, bucket, key, minio.GetObjectOptions{})
	return r, st, err
}

// S3Put writes an object with one request, signed with the SHA-256 of data:
// the server refuses other data. Client.PutObject signs the body of a
// connection without TLS in chunks, with a buffer of 64 KiB for each call;
// the objects of the distributed roles are often smaller than 1 KiB.
func S3Put(ctx context.Context, c *minio.Client, bucket, key string, data []byte, opts minio.PutObjectOptions,
) (minio.UploadInfo, error) {
	opts.DisableContentSha256 = true              // no chunks
	sum, md := sha256.Sum256(data), md5.Sum(data) //nolint:gosec // Content-MD5 is a checksum of S3, not a protection
	return minio.Core{Client: c}.PutObject(ctx, bucket, key, bytes.NewReader(data), int64(len(data)),
		base64.StdEncoding.EncodeToString(md[:]), hex.EncodeToString(sum[:]), opts)
}

func (s *s3Blobs) put(key string, data []byte) error {
	ctx, cancel := context.WithTimeout(context.Background(), s3Timeout)
	defer cancel()
	_, err := S3Put(ctx, s.c, s.bucket, s.prefix+key, data,
		minio.PutObjectOptions{ContentType: "application/octet-stream", ServerSideEncryption: s.sse})
	return err
}

func (s *s3Blobs) get(key string, maxBytes int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), s3Timeout)
	defer cancel()
	o, st, err := S3Get(ctx, s.c, s.bucket, s.prefix+key)
	if err != nil {
		if minio.ToErrorResponse(err).Code == "NoSuchKey" {
			return nil, errNoBlob
		}
		return nil, err
	}
	defer o.Close()
	return readCapped(o, st.Size, maxBytes)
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
		out = append(out, blob{
			key: strings.TrimPrefix(obj.Key, s.prefix), size: obj.Size, mod: obj.LastModified, etag: obj.ETag,
		})
	}
	return out, nil
}

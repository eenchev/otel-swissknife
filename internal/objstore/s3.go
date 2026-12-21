package objstore

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/encrypt"

	"github.com/eenchev/otel-swissknife/internal/storage"
)

// S3 keeps the objects in an S3-compatible bucket under <prefix><sub>.
// Create and Replace use the conditional writes of S3 (If-None-Match and
// If-Match). AWS S3, MinIO and most current servers support them; a
// server without them breaks the guarantees of the leases.
type S3 struct {
	c      *minio.Client
	bucket string
	prefix string
	// sse is the server-side encryption of the puts; nil: the bucket
	// default.
	sse encrypt.ServerSide
}

// s3Timeout bounds one bucket call without a body. A call with a body
// gets s3Timeout plus one second for each MiB (at least 1 MiB/s): a slow
// moment of the store fails the call, and the caller tries again, rather
// than one call that hangs for minutes.
const s3Timeout = 15 * time.Second

func bodyTimeout(size int64) time.Duration {
	return s3Timeout + time.Duration(min(size, 1<<34)>>20)*time.Second
}

// NewS3 connects to the bucket of cfg; sub (for example "shared/") goes
// after cfg.Prefix. It does not make the bucket.
func NewS3(cfg storage.S3Config, sub string) (*S3, error) {
	sse, err := cfg.ServerSide()
	if err != nil {
		return nil, err
	}
	c, err := storage.S3Client(cfg)
	if err != nil {
		return nil, err
	}
	return &S3{c: c, bucket: cfg.Bucket, prefix: cfg.Prefix + sub, sse: sse}, nil
}

func s3Err(err error) error {
	switch minio.ToErrorResponse(err).Code {
	case "NoSuchKey":
		return ErrNotFound
	case "PreconditionFailed":
		return ErrConflict
	case "ConditionalRequestConflict":
		// Another conditional write of the key is in progress.
		return ErrConflict
	}
	return err
}

func (s *S3) object(key string, info minio.ObjectInfo) Object {
	return Object{
		Key: strings.TrimPrefix(key, s.prefix), Size: info.Size, ETag: strings.Trim(info.ETag, `"`),
		Modified: info.LastModified,
	}
}

// Get reads the object.
func (s *S3) Get(ctx context.Context, key string, maxBytes int64) ([]byte, Object, error) {
	if err := checkKey(key); err != nil {
		return nil, Object{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, bodyTimeout(maxBytes))
	defer cancel()
	o, err := s.c.GetObject(ctx, s.bucket, s.prefix+key, minio.GetObjectOptions{})
	if err != nil {
		return nil, Object{}, s3Err(err)
	}
	defer o.Close()
	st, err := o.Stat()
	if err != nil {
		return nil, Object{}, s3Err(err)
	}
	if st.Size > maxBytes {
		return nil, Object{}, ErrTooLarge
	}
	data, err := io.ReadAll(io.LimitReader(o, maxBytes+1))
	if err != nil {
		return nil, Object{}, s3Err(err)
	}
	if int64(len(data)) > maxBytes {
		return nil, Object{}, ErrTooLarge
	}
	return data, s.object(key, st), nil
}

// Head reads the metadata.
func (s *S3) Head(ctx context.Context, key string) (Object, error) {
	if err := checkKey(key); err != nil {
		return Object{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, s3Timeout)
	defer cancel()
	st, err := s.c.StatObject(ctx, s.bucket, s.prefix+key, minio.StatObjectOptions{})
	if err != nil {
		return Object{}, s3Err(err)
	}
	return s.object(key, st), nil
}

func (s *S3) put(ctx context.Context, key string, data []byte, opts minio.PutObjectOptions) (Object, error) {
	if err := checkKey(key); err != nil {
		return Object{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, bodyTimeout(int64(len(data))))
	defer cancel()
	opts.ContentType = "application/octet-stream"
	opts.ServerSideEncryption = s.sse
	// The server checks the MD5 of the body: a damaged upload fails.
	opts.SendContentMd5 = true
	info, err := s.c.PutObject(ctx, s.bucket, s.prefix+key, bytes.NewReader(data), int64(len(data)), opts)
	if err != nil {
		return Object{}, s3Err(err)
	}
	return Object{Key: key, Size: int64(len(data)), ETag: strings.Trim(info.ETag, `"`), Modified: time.Now()}, nil
}

// Put writes the object.
func (s *S3) Put(ctx context.Context, key string, data []byte) (Object, error) {
	return s.put(ctx, key, data, minio.PutObjectOptions{})
}

// Create writes with If-None-Match: *.
func (s *S3) Create(ctx context.Context, key string, data []byte) (Object, error) {
	var opts minio.PutObjectOptions
	opts.SetMatchETagExcept("*")
	o, err := s.put(ctx, key, data, opts)
	if errors.Is(err, ErrConflict) {
		return Object{}, ErrExists
	}
	return o, err
}

// Replace writes with If-Match: etag.
func (s *S3) Replace(ctx context.Context, key string, data []byte, etag string) (Object, error) {
	if etag == "" {
		return Object{}, ErrConflict
	}
	var opts minio.PutObjectOptions
	opts.SetMatchETag(etag)
	o, err := s.put(ctx, key, data, opts)
	if errors.Is(err, ErrNotFound) {
		return Object{}, ErrConflict
	}
	return o, err
}

// Delete removes the object.
func (s *S3) Delete(ctx context.Context, key string) error {
	if err := checkKey(key); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, s3Timeout)
	defer cancel()
	err := s3Err(s.c.RemoveObject(ctx, s.bucket, s.prefix+key, minio.RemoveObjectOptions{}))
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}

// List lists from startAfter: the bucket does not read the keys before
// it.
func (s *S3) List(ctx context.Context, prefix, startAfter string, limit int) ([]Object, error) {
	ctx, cancel := context.WithTimeout(ctx, s3Timeout)
	defer cancel()
	opts := minio.ListObjectsOptions{Prefix: s.prefix + prefix, Recursive: true, MaxKeys: min(limit, 1000)}
	if startAfter != "" {
		opts.StartAfter = s.prefix + startAfter
	}
	out := make([]Object, 0, min(limit, 1000))
	for obj := range s.c.ListObjects(ctx, s.bucket, opts) {
		if obj.Err != nil {
			return nil, s3Err(obj.Err)
		}
		out = append(out, s.object(obj.Key, obj))
		if len(out) == limit {
			break
		}
	}
	return out, nil
}

// Dirs lists with the delimiter "/".
func (s *S3) Dirs(ctx context.Context, prefix string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, s3Timeout)
	defer cancel()
	var out []string
	for obj := range s.c.ListObjects(ctx, s.bucket, minio.ListObjectsOptions{Prefix: s.prefix + prefix}) {
		if obj.Err != nil {
			return nil, s3Err(obj.Err)
		}
		if name, ok := strings.CutSuffix(strings.TrimPrefix(obj.Key, s.prefix+prefix), "/"); ok {
			out = append(out, name)
		}
	}
	return out, nil
}

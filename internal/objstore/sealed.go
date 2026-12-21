package objstore

import (
	"context"
	"fmt"
)

// Cipher encrypts and decrypts object data (storage.Cipher).
type Cipher interface {
	Seal(data []byte) ([]byte, error)
	Open(data []byte) ([]byte, error)
	// Overhead is the number of bytes that Seal adds.
	Overhead() int
}

// sealed encrypts the data of every object of a store. The conditional
// writes stay those of the store. All calls give the plaintext size:
// List and Head take the overhead from the stored size (an object that
// is not encrypted then shows a smaller size).
type sealed struct {
	Store
	c        Cipher
	overhead int64
}

// Seal wraps st: every write encrypts with c, every read decrypts. A nil
// c returns st.
func Seal(st Store, c Cipher) Store {
	if c == nil {
		return st
	}
	return &sealed{Store: st, c: c, overhead: int64(c.Overhead())}
}

func (s *sealed) plainSize(o Object) Object {
	o.Size = max(o.Size-s.overhead, 0)
	return o
}

func (s *sealed) Head(ctx context.Context, key string) (Object, error) {
	o, err := s.Store.Head(ctx, key)
	if err != nil {
		return o, err
	}
	return s.plainSize(o), nil
}

func (s *sealed) List(ctx context.Context, prefix, startAfter string, limit int) ([]Object, error) {
	objs, err := s.Store.List(ctx, prefix, startAfter, limit)
	for i := range objs {
		objs[i] = s.plainSize(objs[i])
	}
	return objs, err
}

func (s *sealed) Get(ctx context.Context, key string, maxBytes int64) ([]byte, Object, error) {
	// The stored object of an old key can be larger: allow the largest
	// overhead (magic, key id, nonce, tag).
	data, o, err := s.Store.Get(ctx, key, maxBytes+max(s.overhead, maxOverhead))
	if err != nil {
		return nil, o, err
	}
	plain, err := s.c.Open(data)
	if err != nil {
		return nil, o, fmt.Errorf("objstore: %s: %w", key, err)
	}
	if int64(len(plain)) > maxBytes {
		return nil, o, ErrTooLarge
	}
	o.Size = int64(len(plain))
	return plain, o, nil
}

// maxOverhead is the most bytes that a storage.Cipher adds.
const maxOverhead = 64

// write seals data and runs put with the sealed data.
func (s *sealed) write(data []byte, put func([]byte) (Object, error)) (Object, error) {
	enc, err := s.c.Seal(data)
	if err != nil {
		return Object{}, err
	}
	o, err := put(enc)
	if err != nil {
		return o, err
	}
	o.Size = int64(len(data))
	return o, nil
}

func (s *sealed) Put(ctx context.Context, key string, data []byte) (Object, error) {
	return s.write(data, func(b []byte) (Object, error) { return s.Store.Put(ctx, key, b) })
}

func (s *sealed) Create(ctx context.Context, key string, data []byte) (Object, error) {
	return s.write(data, func(b []byte) (Object, error) { return s.Store.Create(ctx, key, b) })
}

func (s *sealed) Replace(ctx context.Context, key string, data []byte, etag string) (Object, error) {
	return s.write(data, func(b []byte) (Object, error) { return s.Store.Replace(ctx, key, b, etag) })
}

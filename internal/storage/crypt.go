package storage

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"strings"
)

// sealMagic starts an encrypted blob: magic, the 4-byte key id, the
// 12-byte nonce, then the AES-256-GCM ciphertext.
var sealMagic = []byte("OSKE1")

const keyIDLen = 4

// errPlaintext is returned for a blob without encryption when a key is
// set and plaintext is not allowed.
var errPlaintext = errors.New("the stored data is not encrypted " +
	"(set storage.encryption_allow_plaintext to migrate it)")

// sealer encrypts the blobs with the current key and decrypts them with
// any known key. A nil sealer does nothing.
type sealer struct {
	write     cipher.AEAD // nil: write without encryption
	writeID   [keyIDLen]byte
	keys      map[[keyIDLen]byte]cipher.AEAD
	plaintext bool // read blobs without encryption
}

// parseKey decodes a base64 key of 32 bytes.
func parseKey(s string) ([]byte, error) {
	k, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	if err != nil {
		return nil, fmt.Errorf("the key is not base64: %w", err)
	}
	if len(k) != 32 {
		return nil, fmt.Errorf("the key has %d bytes, want 32 (AES-256)", len(k))
	}
	return k, nil
}

func keyID(k []byte) [keyIDLen]byte {
	sum := sha256.Sum256(k)
	return [keyIDLen]byte(sum[:keyIDLen])
}

// newSealer makes a sealer from the config; nil when no key is set.
func newSealer(c Config) (*sealer, error) {
	return newSealerAt("storage", c.EncryptionKey, c.PreviousEncryptionKeys, c.EncryptionAllowPlaintext)
}

// Cipher encrypts and decrypts blobs with AES-256-GCM, with the same keys
// and format as the capture store. A nil Cipher does nothing.
type Cipher struct{ s *sealer }

// Overhead is the number of bytes that Seal adds: 0 without a write key.
func (c *Cipher) Overhead() int {
	if c.s.write == nil {
		return 0
	}
	return len(sealMagic) + keyIDLen + c.s.write.NonceSize() + c.s.write.Overhead()
}

// NewCipher makes a cipher from a key (base64, 32 bytes), the keys
// before a rotation (decrypt only) and whether data without encryption
// can be read. where names the config section in errors. nil when no key
// is set.
func NewCipher(where, key string, previous []string, allowPlaintext bool) (*Cipher, error) {
	s, err := newSealerAt(where, key, previous, allowPlaintext)
	if err != nil || s == nil {
		return nil, err
	}
	return &Cipher{s: s}, nil
}

// Seal encrypts data with the current key (no key: data unchanged).
func (c *Cipher) Seal(data []byte) ([]byte, error) { return c.s.seal(data) }

// Open decrypts data.
func (c *Cipher) Open(data []byte) ([]byte, error) {
	plain, _, err := c.s.open(data)
	return plain, err
}

func newSealerAt(where, key string, previous []string, allowPlaintext bool) (*sealer, error) {
	if key == "" && len(previous) == 0 {
		return nil, nil //nolint:nilnil // no encryption
	}
	s := &sealer{keys: map[[keyIDLen]byte]cipher.AEAD{}, plaintext: allowPlaintext}
	add := func(name, v string) ([keyIDLen]byte, cipher.AEAD, error) {
		k, err := parseKey(v)
		if err != nil {
			return [keyIDLen]byte{}, nil, fmt.Errorf("%s.%s: %w", where, name, err)
		}
		b, err := aes.NewCipher(k)
		if err != nil {
			return [keyIDLen]byte{}, nil, err
		}
		g, err := cipher.NewGCM(b)
		if err != nil {
			return [keyIDLen]byte{}, nil, err
		}
		id := keyID(k)
		s.keys[id] = g
		return id, g, nil
	}
	for _, v := range previous {
		if _, _, err := add("previous_encryption_keys", v); err != nil {
			return nil, err
		}
	}
	if key != "" {
		id, g, err := add("encryption_key", key)
		if err != nil {
			return nil, err
		}
		s.write, s.writeID = g, id
	} else {
		s.plaintext = true // keys only to read: writes have no encryption
	}
	return s, nil
}

// seal encrypts data with the current key.
func (s *sealer) seal(data []byte) ([]byte, error) {
	if s == nil || s.write == nil {
		return data, nil
	}
	nonce := make([]byte, s.write.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	out := make([]byte, 0, len(sealMagic)+keyIDLen+len(nonce)+len(data)+s.write.Overhead())
	out = append(out, sealMagic...)
	out = append(out, s.writeID[:]...)
	out = append(out, nonce...)
	return s.write.Seal(out, nonce, data, nil), nil
}

// open decrypts data. current is false when the blob does not use the
// write key (another key, or no encryption): see reseal.
func (s *sealer) open(data []byte) (plain []byte, current bool, err error) {
	if !bytes.HasPrefix(data, sealMagic) {
		if s != nil && !s.plaintext {
			return nil, false, errPlaintext
		}
		return data, s == nil || s.write == nil, nil
	}
	if s == nil {
		return nil, false, errors.New("the stored data is encrypted: set storage.encryption_key")
	}
	rest := data[len(sealMagic):]
	if len(rest) < keyIDLen {
		return nil, false, errors.New("the encrypted data is too short")
	}
	id := [keyIDLen]byte(rest[:keyIDLen])
	g, ok := s.keys[id]
	if !ok {
		return nil, false, errors.New("the stored data uses an unknown encryption key")
	}
	rest = rest[keyIDLen:]
	if len(rest) < g.NonceSize() {
		return nil, false, errors.New("the encrypted data is too short")
	}
	plain, err = g.Open(nil, rest[:g.NonceSize()], rest[g.NonceSize():], nil)
	if err != nil {
		return nil, false, fmt.Errorf("decrypt: %w", err)
	}
	return plain, s.write != nil && id == s.writeID, nil
}

// changed reports whether blobs can be stored with another key than the
// current one, or without encryption.
func (s *sealer) changed() bool {
	if s == nil {
		return false
	}
	if s.write == nil {
		return true
	}
	return s.plaintext || len(s.keys) > 1
}

// reseal writes the blobs that do not use the current key again. After it,
// the previous keys are not necessary. A blob that does not open or write
// stays as it is.
func reseal(b blobs, s *sealer, list []blob) {
	if !s.changed() {
		return
	}
	n := 0
	for _, bl := range list {
		ok, err := resealOne(b, s, bl)
		if err != nil {
			slog.Warn("storage: writing with the current encryption key", "key", bl.key, "err", err)
		} else if ok {
			n++
		}
	}
	if n > 0 {
		slog.Info("storage: wrote the stored data again with the current encryption settings", "files", n)
	}
}

func resealOne(b blobs, s *sealer, bl blob) (written bool, err error) {
	raw, err := b.get(bl.key, bl.size)
	if errors.Is(err, errNoBlob) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	data, current, err := s.open(raw)
	if err != nil || current {
		return false, err
	}
	if data, err = s.seal(data); err != nil {
		return false, err
	}
	return true, b.put(bl.key, data)
}

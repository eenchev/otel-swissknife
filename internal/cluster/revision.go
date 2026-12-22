package cluster

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
)

// RevisionNone is the revision without settings from Main: the instance
// uses only its config file.
const RevisionNone = "none"

// Revision identifies the settings bundle of one instance: the
// cluster-wide settings and its overrides. It is the digest of their
// stored text, thus the same settings have the same revision, and Main
// and the instance get the same one also when their versions differ.
// Settings without a field are not in the bundle.
func Revision(cluster, instance Desired) string {
	h := sha256.New()
	empty := true
	for _, f := range []struct {
		name string
		raw  []byte
	}{{"cluster", cluster.raw}, {"instance", instance.raw}} {
		if len(f.raw) == 0 || string(f.raw) == "{}" {
			continue
		}
		empty = false
		for _, part := range [][]byte{[]byte(f.name), f.raw} {
			var n [8]byte
			binary.BigEndian.PutUint64(n[:], uint64(len(part)))
			h.Write(n[:])
			h.Write(part)
		}
	}
	if empty {
		return RevisionNone
	}
	return hex.EncodeToString(h.Sum(nil)[:16])
}

package ingest

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/twmb/franz-go/pkg/kgo"
	"google.golang.org/protobuf/encoding/protowire"
)

// archiveMagic starts each archive object.
const archiveMagic = "OSKINGRESS1\n"

// Object is one archive object: the records of one topic partition, in
// offset order.
type Object struct {
	Key  string
	Data []byte
}

// ArchiveObjects groups records by topic partition. The key is made of the
// topic, partition and offset range only, thus a second worker that
// archives the same range again writes the same object:
//
//	v1/<topic>/<yyyy>/<mm>/<dd>/<partition>/<first offset>-<last offset>.events
//
// The date is the time stamp of the first record (UTC). The data is
// archiveMagic, then for each record the length of its value (a protobuf
// varint) and the value: the encoded event, unchanged.
func ArchiveObjects(recs []*kgo.Record) []Object {
	type tp struct {
		topic string
		part  int32
	}
	var order []tp
	groups := map[tp][]*kgo.Record{}
	for _, r := range recs {
		k := tp{r.Topic, r.Partition}
		if _, ok := groups[k]; !ok {
			order = append(order, k)
		}
		groups[k] = append(groups[k], r)
	}
	out := make([]Object, 0, len(order))
	for _, k := range order {
		rs := groups[k]
		first, last := rs[0], rs[len(rs)-1]
		var b bytes.Buffer
		b.WriteString(archiveMagic)
		for _, r := range rs {
			b.Write(protowire.AppendVarint(nil, uint64(len(r.Value))))
			b.Write(r.Value)
		}
		t := first.Timestamp.UTC()
		key := fmt.Sprintf("v1/%s/%04d/%02d/%02d/%d/%020d-%020d.events",
			k.topic, t.Year(), t.Month(), t.Day(), k.part, first.Offset, last.Offset)
		out = append(out, Object{Key: key, Data: b.Bytes()})
	}
	return out
}

// ReadArchive decodes an archive object into its events. An event of
// another major version stops the read with ErrVersion.
func ReadArchive(data []byte) ([]*Event, error) {
	if !bytes.HasPrefix(data, []byte(archiveMagic)) {
		return nil, errors.New("not an ingress archive object")
	}
	data = data[len(archiveMagic):]
	var out []*Event
	for len(data) > 0 {
		v, n := protowire.ConsumeBytes(data)
		if n < 0 {
			return out, fmt.Errorf("archive: %w", protowire.ParseError(n))
		}
		data = data[n:]
		ev, err := Unmarshal(v)
		if err != nil {
			return out, err
		}
		out = append(out, ev)
	}
	return out, nil
}

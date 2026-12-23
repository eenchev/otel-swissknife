// Package ingest is the common ingestion boundary of the proxy. Each
// receiver (an adapter) turns what it receives into one IngressEvent. In
// the ingestor role, the Boundary writes each event to the ingress archive
// in the shared storage before the receiver accepts the request; the
// analyzers read the archive. In the standalone role (the default) the
// boundary does nothing.
//
// The wire format of an event is protobuf, written with protowire. The
// schema is api/ingress/v1/event.proto (docs/ingest.md).
package ingest

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"time"

	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/model"
)

// Version is the major version of the event schema. A reader accepts the
// events of its own major version only. A new field in the same major
// version is compatible: readers skip the fields that they do not know.
const Version = 1

// Protocols: the protocol of the source.
const (
	ProtocolOTLP       = "otlp"
	ProtocolArrow      = "otel_arrow"
	ProtocolKafka      = "kafka_otlp"
	ProtocolZipkin     = "zipkin"
	ProtocolJaeger     = "jaeger"
	ProtocolPrometheus = "prometheus_remote_write"
	// ProtocolInternal is a request that the ingestor made itself, for the
	// Composer, a load or a replay (Receiver tells which).
	ProtocolInternal = "internal"
)

// Transports: how the source sent the data.
const (
	TransportGRPC  = "grpc"
	TransportHTTP  = "http"
	TransportKafka = "kafka"
	TransportUDP   = "udp"
	// TransportInternal is no network at all.
	TransportInternal = "internal"
)

// Encodings: the wire encoding of the original payload.
const (
	EncodingProtobuf      = "protobuf"
	EncodingJSON          = "json"
	EncodingArrow         = "arrow"
	EncodingThriftCompact = "thrift_compact"
	EncodingThriftBinary  = "thrift_binary"
	EncodingRemoteWriteV1 = "prometheus_remote_write_v1"
	EncodingRemoteWriteV2 = "prometheus_remote_write_v2"
)

// Boundaries: where the adapter took the original payload (Raw.Boundary).
const (
	// BoundaryHTTPBody is the HTTP body after the Content-Encoding is
	// removed.
	BoundaryHTTPBody = "http_body_decoded"
	// BoundaryGRPCMessage is one gRPC message after the gRPC framework
	// removed the framing and the grpc-encoding. These are not the bytes on
	// the network.
	BoundaryGRPCMessage = "grpc_message"
	// BoundaryArrowBatch is one BatchArrowRecords message of an Arrow
	// stream, before the Arrow records are decoded.
	BoundaryArrowBatch = "arrow_batch"
	// BoundaryKafkaValue is the value of the source Kafka record.
	BoundaryKafkaValue = "kafka_value"
	// BoundaryUDPDatagram is one UDP datagram.
	BoundaryUDPDatagram = "udp_datagram"
)

// Raw is the original payload, separate from the canonical OTLP.
type Raw struct {
	Data            []byte
	ContentType     string
	ContentEncoding string
	// Decoded is true when the adapter removed the content encoding (or
	// the grpc-encoding) before it kept Data.
	Decoded  bool
	Boundary string
	// isOTLP is set while an event is decoded whose Data is its Canonical.
	isOTLP bool
}

// Ref points to a payload that is too large for the event: an object in
// the payload store (the payloads of the ingress archive).
type Ref struct {
	Store  string // file | s3
	Key    string
	Size   int64
	SHA256 string // hex
}

// Header is one source Kafka record header.
type Header struct {
	Key   string
	Value []byte
}

// KafkaSource is the position of the source Kafka record.
type KafkaSource struct {
	// Cluster is the cluster id of the source brokers (or their sorted
	// addresses when the brokers do not tell it).
	Cluster   string
	Topic     string
	Partition int32
	Offset    int64
	Key       []byte
	Headers   []Header
	Timestamp time.Time
	Group     string
}

// ArrowSource is the place of a batch in its Arrow stream.
type ArrowSource struct {
	// StreamID is made by the receiver for each stream.
	StreamID string
	// BatchID is the id that the client gave the batch.
	BatchID int64
	// Seq counts the batches of the stream, from 1.
	Seq uint64
	// Requests is the number of OTLP requests that the batch holds.
	Requests int
}

// Event is the common, versioned ingestion event.
type Event struct {
	Version  uint32
	ID       string
	Tenant   string
	Ingestor string
	Boot     string
	// RequestID is the id of the request: the Arrow stream id and batch
	// sequence, or the source Kafka position, or the event id.
	RequestID string
	Received  time.Time
	Signal    model.Signal
	Protocol  string
	Transport string
	Encoding  string
	// Receiver is the transport label of the receiver stats (grpc,
	// http/json, arrow, zipkin and so on).
	Receiver string
	Raw      *Raw
	// RawOmitted tells why Raw is not in the event ("disabled": the
	// ingestor keeps no raw payloads; "internal": the ingestor made the
	// request); empty when it is.
	RawOmitted string
	// RawRef is set when Raw.Data is in the payload store; Raw.Data is
	// empty then.
	RawRef *Ref
	// Canonical is the decoded data as an OTLP protobuf export request.
	Canonical []byte
	// CanonicalRef is set when Canonical is in the payload store.
	CanonicalRef *Ref
	Items        int
	Peer         string
	UserAgent    string
	// Headers are the request headers or gRPC metadata, with secret
	// values redacted (flow.Redact).
	Headers       map[string]string
	NoCapture     bool
	SelfTelemetry bool
	Kafka         *KafkaSource
	Arrow         *ArrowSource
	// Deliveries are what the destinations did with earlier events of the
	// same partition. An event with them has no telemetry.
	Deliveries []flow.Delivery
	// Partition is the partition that the archive writer gave the event.
	// It is not part of the wire format.
	Partition int
	// Queued is called when the event has its place in the archive, before
	// it is committed (nil: not called). An adapter that must keep an order
	// then sends its next event, and the two share one commit. It is not
	// part of the wire format.
	Queued func()
}

// Source is the provenance of the event for the request record of a
// captured item.
func (e *Event) Source() *flow.Source {
	return &flow.Source{
		EventID: e.ID, Tenant: e.Tenant, Ingestor: e.Ingestor, Boot: e.Boot, RequestID: e.RequestID,
		Protocol: e.Protocol, Transport: e.Transport, Encoding: e.Encoding,
		Partition: e.Partition,
	}
}

// NewID returns a new event id: 32 hex digits, the first 12 the time in
// milliseconds, thus ids sort by creation time.
func NewID(now time.Time) string {
	var b [16]byte
	ms := uint64(now.UnixMilli())
	for i := range 6 {
		b[i] = byte(ms >> (40 - 8*i)) //nolint:gosec // one byte of ms
	}
	_, _ = rand.Read(b[6:])
	return hex.EncodeToString(b[:])
}

// KafkaID is the stable id of the event of a source Kafka record: the
// source cluster, topic, partition and offset. The same record (after a
// redelivery, or read by another group) always gets the same id.
func KafkaID(cluster, topic string, partition int32, offset int64) string {
	h := sha256.New()
	for _, s := range []string{cluster, topic} {
		h.Write([]byte(s))
		h.Write([]byte{0})
	}
	var b [12]byte
	for i := range 4 {
		b[i] = byte(uint32(partition) >> (24 - 8*i)) //nolint:gosec // bit copy
	}
	for i := range 8 {
		b[4+i] = byte(uint64(offset) >> (56 - 8*i)) //nolint:gosec // bit copy
	}
	h.Write(b[:])
	return "k" + hex.EncodeToString(h.Sum(nil)[:16])
}

// SourceLabel names the source protocol for the metrics: otlp_grpc,
// otlp_http, otel_arrow, kafka_otlp, zipkin_http, jaeger_http,
// jaeger_grpc, jaeger_udp, prometheus_remote_write or internal.
func (e *Event) SourceLabel() string {
	switch e.Protocol {
	case ProtocolOTLP, ProtocolZipkin, ProtocolJaeger:
		return e.Protocol + "_" + e.Transport
	}
	return e.Protocol
}

package receiver

import (
	"bytes"
	"context"
	"maps"
	"strconv"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/arrow"
	"github.com/eenchev/otel-swissknife/internal/flow"
	"github.com/eenchev/otel-swissknife/internal/ingest"
	"github.com/eenchev/otel-swissknife/internal/model"
	"github.com/eenchev/otel-swissknife/internal/stats"
)

// arrowBatch takes one batch that the Arrow receiver decoded. The whole
// batch is one event: the original BatchArrowRecords message is its raw
// payload, and its requests, merged into one OTLP request, are the
// canonical data. The client gets the batch status only after the event
// crossed the boundary and each request went through the pipeline.
func (r *Receivers) arrowBatch(ctx context.Context, b *arrow.Batch) error {
	msgs := make([]proto.Message, len(b.Requests))
	for i, otlp := range b.Requests {
		msgs[i] = model.NewRequest(b.Signal)
		if err := proto.Unmarshal(otlp, msgs[i]); err != nil {
			r.p.Rejected(b.Signal, Arrow, stats.ReasonDecode)
			return status.Errorf(codes.InvalidArgument, "decode %s: %v", b.Signal, err)
		}
	}
	var src *flow.Source
	if bd := r.boundary; bd.Active() {
		var err error
		if src, err = r.admitArrow(ctx, b, bd); err != nil {
			return ingestError(err)
		}
	}
	for i, otlp := range b.Requests {
		meta := grpcMeta(ctx, Arrow, len(otlp))
		if len(b.Headers) > 0 {
			if meta.Headers == nil {
				meta.Headers = map[string][]string{}
			}
			maps.Copy(meta.Headers, b.Headers)
		}
		// The event of the batch crossed the boundary already.
		in := &intake{sig: b.Signal, msg: msgs[i], raw: otlp, meta: meta, admitted: src}
		if _, err := r.handleGRPC(ctx, in); err != nil {
			return err
		}
	}
	return nil
}

// admitArrow writes the event of a batch.
func (r *Receivers) admitArrow(ctx context.Context, b *arrow.Batch, bd *ingest.Boundary) (*flow.Source, error) {
	meta := grpcMeta(ctx, Arrow, 0)
	if len(b.Headers) > 0 {
		if meta.Headers == nil {
			meta.Headers = map[string][]string{}
		}
		maps.Copy(meta.Headers, b.Headers)
	}
	merged := bytes.Join(b.Requests, nil) // protobuf: concatenated requests merge into one
	msg := model.NewRequest(b.Signal)
	if err := proto.Unmarshal(merged, msg); err != nil {
		return nil, err
	}
	ev := &ingest.Event{
		Signal: b.Signal, Protocol: ingest.ProtocolArrow, Transport: ingest.TransportGRPC,
		Encoding: ingest.EncodingArrow, Receiver: Arrow, Canonical: merged, Items: model.CountItems(msg),
		RequestID: b.StreamID + "/" + strconv.FormatUint(b.Seq, 10),
		Peer:      meta.Peer, UserAgent: meta.UserAgent, Headers: flow.Redact(meta.Headers),
		Arrow: &ingest.ArrowSource{StreamID: b.StreamID, BatchID: b.BatchID, Seq: b.Seq, Requests: len(b.Requests)},
	}
	if b.Raw != nil {
		ev.Raw = &ingest.Raw{
			Data: b.Raw, ContentType: "application/x-protobuf; message=BatchArrowRecords",
			Boundary: ingest.BoundaryArrowBatch,
		}
	}
	if err := bd.Admit(ctx, ev); err != nil {
		r.p.Rejected(b.Signal, Arrow, stats.ReasonIngest)
		return nil, err
	}
	src := ev.Source()
	src.Requests = len(b.Requests)
	return src, nil
}

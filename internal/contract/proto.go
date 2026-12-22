package contract

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/eenchev/otel-swissknife/internal/compression"
	"github.com/eenchev/otel-swissknife/internal/model"
)

// zstdMagic starts a zstd stream.
var zstdMagic = []byte{0x28, 0xb5, 0x2f, 0xfd}

// readData reads one input of any form: JSON, protobuf, or zstd.
func readData(data []byte, source string, sig model.Signal) ([]Item, error) {
	if bytes.HasPrefix(data, zstdMagic) {
		var err error
		if data, err = unzstd(data, source); err != nil {
			return nil, err
		}
	}
	if isJSON(data) {
		return readJSON(data, source)
	}
	var out []Item
	for n, frame := range frames(data) {
		items, err := readFrame(frame, source, sig)
		if err != nil {
			return nil, fmt.Errorf("%s: message %d: %w", source, n+1, err)
		}
		out = append(out, items...)
	}
	return out, nil
}

// readFrame reads one length-prefixed message: OTLP protobuf, or a zstd
// frame of the file exporter (protobuf or JSON).
func readFrame(frame []byte, source string, sig model.Signal) ([]Item, error) {
	if bytes.HasPrefix(frame, zstdMagic) {
		var err error
		if frame, err = unzstd(frame, source); err != nil {
			return nil, err
		}
		if isJSON(frame) {
			return readJSON(frame, source)
		}
	}
	if sig == "" {
		sig = signalOfName(source)
	}
	if sig == "" {
		return nil, errors.New("OTLP protobuf does not tell its signal: set -signal, or put " +
			"traces, metrics, logs or profiles in the file name")
	}
	msg := model.NewRequest(sig)
	if err := model.Unmarshal(frame, msg); err != nil {
		return nil, fmt.Errorf("not an OTLP protobuf %s request: %w", sig, err)
	}
	return walk(msg, source), nil
}

// isJSON tells whether data starts as a JSON object. The brace alone is
// not enough: a protobuf request starts with a line feed (the tag of field
// 1) and its size, which can be the byte of a brace.
func isJSON(data []byte) bool {
	t := bytes.TrimSpace(data)
	if len(t) == 0 {
		return true
	}
	if t[0] != '{' {
		return false
	}
	t = bytes.TrimSpace(t[1:])
	return len(t) == 0 || t[0] == '"' || t[0] == '}'
}

func unzstd(data []byte, source string) ([]byte, error) {
	out, err := compression.Decode(compression.Zstd, bytes.NewReader(data), MaxInput)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", source, err)
	}
	if len(out) > MaxInput {
		return nil, fmt.Errorf("%s: larger than %d MiB", source, MaxInput>>20)
	}
	return out, nil
}

// frames splits length-prefixed messages (a 4-byte big-endian size before
// each message). When the data is not cut exactly so, it is one message.
func frames(data []byte) [][]byte {
	var out [][]byte
	for rest := data; len(rest) > 0; {
		if len(rest) < 4 {
			return [][]byte{data}
		}
		size := int64(binary.BigEndian.Uint32(rest))
		if size > int64(len(rest)-4) {
			return [][]byte{data}
		}
		out = append(out, rest[4:4+size])
		rest = rest[4+size:]
	}
	return out
}

// signalOfName finds a signal name in the base name of a file.
func signalOfName(path string) model.Signal {
	base := strings.ToLower(filepath.Base(path))
	for _, sig := range model.AllSignals {
		if strings.Contains(base, string(sig)) {
			return sig
		}
	}
	return ""
}

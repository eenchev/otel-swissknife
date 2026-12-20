package contract

import (
	"fmt"
	"io"

	"google.golang.org/protobuf/proto"

	"github.com/eenchev/otel-swissknife/internal/otlpjson"
	"github.com/eenchev/otel-swissknife/internal/pii"
)

// mainFixture runs `contract fixture`: it writes the export requests of
// the inputs (files, or a capture with -proxy) as OTLP/JSON, one request
// on each line. The output is a fixture for `contract check`. With
// -redact, secrets and personal data are masked first.
func mainFixture(f cliFlags, inputs []string, stdin io.Reader, stdout, stderr io.Writer) int {
	items, err := gather(f, inputs, stdin)
	if err == nil {
		err = writeFixture(stdout, items, f.redact)
	}
	if err != nil {
		fmt.Fprintln(stderr, "contract:", err)
		return ExitUsage
	}
	return ExitPass
}

func writeFixture(w io.Writer, items []Item, redact bool) error {
	seen := map[proto.Message]bool{}
	for _, it := range items {
		if it.req == nil || seen[it.req] {
			continue
		}
		seen[it.req] = true
		msg := it.req
		if redact {
			msg = proto.Clone(msg)
			pii.ScrubMessage(msg, nil)
		}
		data, err := otlpjson.Marshal(msg)
		if err != nil {
			return err
		}
		if _, err := w.Write(append(data, '\n')); err != nil {
			return err
		}
	}
	return nil
}

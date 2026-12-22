package compression

import (
	"bytes"
	"testing"
)

func BenchmarkDecode(b *testing.B) {
	body := bytes.Repeat([]byte("service.name=orders http.request.method=GET "), 200)
	for _, enc := range []string{Gzip, Zstd} {
		b.Run(enc, func(b *testing.B) {
			data, err := Encode(enc, body)
			if err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			for b.Loop() {
				if _, err := Decode(enc, bytes.NewReader(data), 1<<20); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkEncode(b *testing.B) {
	body := bytes.Repeat([]byte("service.name=orders http.request.method=GET "), 200)
	for _, enc := range []string{Gzip, Zstd} {
		b.Run(enc, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := Encode(enc, body); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

package config

import (
	"strings"
	"testing"
	"time"
)

func TestBatchDefaultsAndLimits(t *testing.T) {
	d := Destination{Name: "b", Type: TypeBlackhole, Batch: &Batch{Enabled: true}}
	if err := d.Normalize(); err != nil {
		t.Fatal(err)
	}
	if b := d.Batch; !b.Active() || b.MaxItems != BatchDefaultItems || b.MaxBytes != BatchDefaultBytes || b.Timeout != BatchDefaultWait {
		t.Errorf("defaults %+v", b)
	}
	if (&Batch{}).Active() || (*Batch)(nil).Active() {
		t.Error("off batch is active")
	}
	for _, b := range []Batch{
		{MaxItems: BatchMaxItems + 1},
		{MaxBytes: 10},
		{MaxBytes: BatchMaxBytes + 1},
		{Timeout: Duration(time.Microsecond)},
		{Timeout: Duration(2 * time.Minute)},
	} {
		d := Destination{Name: "b", Type: TypeBlackhole, Batch: &b}
		if err := d.Normalize(); err == nil || !strings.Contains(err.Error(), "batch.") {
			t.Errorf("%+v: %v", b, err)
		}
	}
}

func TestCompressionNames(t *testing.T) {
	for _, c := range []string{"", "none", "gzip", "zstd", "snappy", "lz4"} {
		d := Destination{Name: "d", Endpoint: "localhost:4317", Compression: c}
		err := d.Normalize()
		if (err != nil) != (c == "lz4") {
			t.Errorf("%q: %v", c, err)
		}
	}
}

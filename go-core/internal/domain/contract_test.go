package domain

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// Each contract example (spec §8) must decode into its Go type with no unknown
// fields and re-encode to semantically identical JSON (same keys, nulls and
// timestamp strings such as "…20.000Z").
func TestContractsRoundTrip(t *testing.T) {
	tests := []struct {
		file string
		new  func() any
	}{
		{"detections.json", func() any { return &DetectionsMsg{} }},
		{"overlay.json", func() any { return &OverlayMsg{} }},
		{"analytics.json", func() any { return &AnalyticsMsg{} }},
	}
	for _, tc := range tests {
		t.Run(tc.file, func(t *testing.T) {
			src, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "contracts", tc.file))
			if err != nil {
				t.Fatal(err)
			}
			v := tc.new()
			dec := json.NewDecoder(bytes.NewReader(src))
			dec.DisallowUnknownFields()
			if err := dec.Decode(v); err != nil {
				t.Fatalf("decode: %v", err)
			}
			out, err := json.Marshal(v)
			if err != nil {
				t.Fatalf("encode: %v", err)
			}
			var want, got any
			if err := json.Unmarshal(src, &want); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(out, &got); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(want, got) {
				t.Fatalf("round trip mismatch\nwant: %s\ngot:  %s", src, out)
			}
		})
	}
}

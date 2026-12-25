package avrobench

import (
	"testing"

	hamba "github.com/hamba/avro/v2"
)

// findCase returns the named Case or fails the benchmark.
func findCase(b *testing.B, name string) Case {
	b.Helper()
	for _, c := range Cases {
		if c.Name == name {
			return c
		}
	}
	b.Fatalf("case %q not found", name)
	return Case{}
}

// BenchmarkPulsarPattern models apache/pulsar-client-go's pulsar/schema.go:
// avro.Parse(schemaDef) once, when the AvroSchema is constructed, then
// avro.Unmarshal(codec, data, v) per message into whatever type the caller
// passed to Schema.Decode. That is a cached codec and a typed destination, so
// the arms are BenchmarkDecodeTyped's. iskorotkov is the fork proposed in
// apache/pulsar-client-go#1518, twmb the alternative raised in
// apache/pulsar-client-go#1526; goavro cannot fill a caller-supplied v.
func BenchmarkPulsarPattern(b *testing.B) {
	for _, c := range Cases {
		b.Run(c.Name, func(b *testing.B) {
			benchTypedDecode(b, c)
		})
	}
}

// BenchmarkCodecCacheEffect contrasts a codec parsed once against one
// re-parsed on every message, both decoding the same payload, as one
// decode-loop number instead of two figures (BenchmarkParse, BenchmarkDecodeTyped)
// a reader has to combine by hand. hamba stands in for "one library" here
// because it is the one pulsar-client-go depends on today, so this is the
// cost pulsar would pay if AvroSchema's constructor-time Parse were ever
// replaced with a per-message one.
func BenchmarkCodecCacheEffect(b *testing.B) {
	c := findCase(b, "nested")

	b.Run("cached", func(b *testing.B) {
		b.Run("hamba", func(b *testing.B) {
			schema := hamba.MustParse(c.SchemaJSON) // parsed once, outside the loop
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				dst := c.NewTyped()
				if err := hamba.Unmarshal(schema, c.Payload, dst); err != nil {
					b.Fatal(err)
				}
			}
		})
	})

	b.Run("reparsed", func(b *testing.B) {
		b.Run("hamba", func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				schema := hamba.MustParse(c.SchemaJSON) // parsed every message
				dst := c.NewTyped()
				if err := hamba.Unmarshal(schema, c.Payload, dst); err != nil {
					b.Fatal(err)
				}
			}
		})
	})
}

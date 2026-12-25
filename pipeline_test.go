package avrobench

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	hamba "github.com/hamba/avro/v2"
	isko "github.com/iskorotkov/avro/v2"
	goavro "github.com/linkedin/goavro/v2"
	twmb "github.com/twmb/avro"
)

// The benchmarks in this file model bento's internal/impl/confluent/serde_avro.go
// hot path end to end, not the single-stage decode BenchmarkDecodeDynamic
// measures. Decode there is native, _, err := codec.NativeFromBinary(b) followed
// by jb, err := codec.TextualFromNative(nil, native) — binary in, JSON bytes
// out — and encode is the mirror: NativeFromTextual then BinaryFromNative.
// A pipeline also picks its goavro codec from config, between NewCodec (unions
// render as the wrapped {"string":"x"} form) and NewCodecForStandardJSONFull
// (bare values); both appear here as separate arms because the union finding
// in RESULTS.md was measured in only one of the two.

// schemaRegistryID is the one schema ID every fixture is framed under. A real
// registry client keys a codec cache by ID; a single-entry map still pays for
// the lookup, which is the cost this harness wants inside the timer.
const schemaRegistryID = 42

// stripConfluentHeader removes the magic byte and big-endian schema ID that
// schema_registry_decode strips before every decode, returning the ID so the
// codec-cache lookup is part of the measured work rather than assumed away.
func stripConfluentHeader(b []byte) (uint32, []byte) {
	return binary.BigEndian.Uint32(b[1:5]), b[5:]
}

// benchGoavroSRDecode times one goavro codec mode over the full decode path.
func benchGoavroSRDecode(b *testing.B, codec *goavro.Codec, framed []byte) {
	codecs := map[uint32]*goavro.Codec{schemaRegistryID: codec}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		id, payload := stripConfluentHeader(framed)
		codec := codecs[id]
		native, _, err := codec.NativeFromBinary(payload)
		if err != nil {
			b.Fatal(err)
		}
		if _, err := codec.TextualFromNative(nil, native); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkSRDecode is the full decode path: Confluent-framed binary in, JSON
// bytes out. goavro and twmb both have a schema-aware textual encoder
// (TextualFromNative / EncodeJSON) and use it here, TaggedUnions on the twmb
// side to match goavro's wrapped-union dialect. hamba and iskorotkov have no
// such encoder at all — Marshal/Unmarshal only ever produce binary — so those
// two fall back to decode-into-`any` plus encoding/json.Marshal because
// nothing else is available to them, not because this harness chose to
// simplify. Every arm looks its codec up once per message.
func BenchmarkSRDecode(b *testing.B) {
	for _, c := range Cases {
		framed := ConfluentFrame(schemaRegistryID, c.Payload)
		in := newJSONInputs(b, c)

		b.Run(c.Name, func(b *testing.B) {
			b.Run("goavro-plain", func(b *testing.B) {
				benchGoavroSRDecode(b, in.plainCodec, framed)
			})

			b.Run("goavro-stdjson", func(b *testing.B) {
				benchGoavroSRDecode(b, in.stdCodec, framed)
			})

			b.Run("hamba", func(b *testing.B) {
				schemas := map[uint32]hamba.Schema{schemaRegistryID: hamba.MustParse(c.SchemaJSON)}
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					id, payload := stripConfluentHeader(framed)
					var out any
					if err := hamba.Unmarshal(schemas[id], payload, &out); err != nil {
						b.Fatal(err)
					}
					if _, err := json.Marshal(out); err != nil {
						b.Fatal(err)
					}
				}
			})

			b.Run("iskorotkov", func(b *testing.B) {
				schemas := map[uint32]isko.Schema{schemaRegistryID: isko.MustParse(c.SchemaJSON)}
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					id, payload := stripConfluentHeader(framed)
					var out any
					if err := isko.Unmarshal(schemas[id], payload, &out); err != nil {
						b.Fatal(err)
					}
					if _, err := json.Marshal(out); err != nil {
						b.Fatal(err)
					}
				}
			})

			b.Run("twmb", func(b *testing.B) {
				schemas := map[uint32]*twmb.Schema{schemaRegistryID: twmb.MustParse(c.SchemaJSON)}
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					id, payload := stripConfluentHeader(framed)
					schema := schemas[id]
					var out any
					if _, err := schema.Decode(payload, &out); err != nil {
						b.Fatal(err)
					}
					if _, err := schema.EncodeJSON(out, twmb.TaggedUnions()); err != nil {
						b.Fatal(err)
					}
				}
			})
		})
	}
}

// jsonInputs holds one fixture as JSON in both of goavro's dialects, with the
// codec that wrote each: wrapped unions from NewCodec (the goavro-plain arms),
// bare values from NewCodecForStandardJSONFull (goavro-stdjson).
type jsonInputs struct {
	plainCodec, stdCodec *goavro.Codec
	wrapped, bare        []byte
}

func newJSONInputs(tb testing.TB, c Case) jsonInputs {
	tb.Helper()
	build := func(newCodec func(string) (*goavro.Codec, error)) (*goavro.Codec, []byte) {
		codec, err := newCodec(c.SchemaJSON)
		if err != nil {
			tb.Fatalf("%s: %v", c.Name, err)
		}
		native, _, err := codec.NativeFromBinary(c.Payload)
		if err != nil {
			tb.Fatalf("%s: %v", c.Name, err)
		}
		text, err := codec.TextualFromNative(nil, native)
		if err != nil {
			tb.Fatalf("%s: %v", c.Name, err)
		}
		return codec, text
	}
	var in jsonInputs
	in.plainCodec, in.wrapped = build(goavro.NewCodec)
	in.stdCodec, in.bare = build(goavro.NewCodecForStandardJSONFull)
	return in
}

func benchGoavroSREncode(b *testing.B, codec *goavro.Codec, text []byte) {
	codecs := map[uint32]*goavro.Codec{schemaRegistryID: codec}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		codec := codecs[schemaRegistryID]
		datum, _, err := codec.NativeFromTextual(text)
		if err != nil {
			b.Fatal(err)
		}
		bin, err := codec.BinaryFromNative(nil, datum)
		if err != nil {
			b.Fatal(err)
		}
		_ = ConfluentFrame(schemaRegistryID, bin)
	}
}

// benchTwmbSREncode runs twmb over both dialects: bare via json.Unmarshal +
// Encode, wrapped via DecodeJSON(..., TaggedUnions).
func benchTwmbSREncode(b *testing.B, c Case, in jsonInputs) {
	b.Run("twmb-bare", func(b *testing.B) {
		schemas := map[uint32]*twmb.Schema{schemaRegistryID: twmb.MustParse(c.SchemaJSON)}
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			schema := schemas[schemaRegistryID]
			var v any
			if err := json.Unmarshal(in.bare, &v); err != nil {
				b.Fatal(err)
			}
			datum, err := schema.Encode(v)
			if err != nil {
				b.Fatal(err)
			}
			_ = ConfluentFrame(schemaRegistryID, datum)
		}
	})

	b.Run("twmb-wrapped", func(b *testing.B) {
		schemas := map[uint32]*twmb.Schema{schemaRegistryID: twmb.MustParse(c.SchemaJSON)}
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			schema := schemas[schemaRegistryID]
			var v any
			if err := schema.DecodeJSON(in.wrapped, &v, twmb.TaggedUnions()); err != nil {
				b.Fatal(err)
			}
			datum, err := schema.Encode(v)
			if err != nil {
				b.Fatal(err)
			}
			_ = ConfluentFrame(schemaRegistryID, datum)
		}
	})
}

// BenchmarkSREncode is the mirror of BenchmarkSRDecode: JSON bytes in,
// Confluent-framed binary out. Each goavro arm reads the dialect its own codec
// writes, and twmb runs both, so it is compared against goavro-stdjson and
// goavro-plain on like-for-like input. hamba and iskorotkov have no textual
// codec, and Marshal rejects a float64 for an int, long or float field and a
// string for bytes, so both skip on every fixture here; a schema of only strings
// and doubles would run. BenchmarkSREncodeCoerced measures them behind a shim.
func BenchmarkSREncode(b *testing.B) {
	for _, c := range Cases {
		in := newJSONInputs(b, c)
		var probe any
		if err := json.Unmarshal(in.bare, &probe); err != nil {
			b.Fatal(err)
		}

		b.Run(c.Name, func(b *testing.B) {
			b.Run("goavro-plain", func(b *testing.B) {
				benchGoavroSREncode(b, in.plainCodec, in.wrapped)
			})

			b.Run("goavro-stdjson", func(b *testing.B) {
				benchGoavroSREncode(b, in.stdCodec, in.bare)
			})

			b.Run("hamba", func(b *testing.B) {
				schemas := map[uint32]hamba.Schema{schemaRegistryID: hamba.MustParse(c.SchemaJSON)}
				if _, err := hamba.Marshal(schemas[schemaRegistryID], probe); err != nil {
					b.Skipf("hamba.Marshal on json.Unmarshal(any) input: %v", err)
				}
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					var v any
					if err := json.Unmarshal(in.bare, &v); err != nil {
						b.Fatal(err)
					}
					datum, err := hamba.Marshal(schemas[schemaRegistryID], v)
					if err != nil {
						b.Fatal(err)
					}
					_ = ConfluentFrame(schemaRegistryID, datum)
				}
			})

			b.Run("iskorotkov", func(b *testing.B) {
				schemas := map[uint32]isko.Schema{schemaRegistryID: isko.MustParse(c.SchemaJSON)}
				if _, err := isko.Marshal(schemas[schemaRegistryID], probe); err != nil {
					b.Skipf("isko.Marshal on json.Unmarshal(any) input: %v", err)
				}
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					var v any
					if err := json.Unmarshal(in.bare, &v); err != nil {
						b.Fatal(err)
					}
					datum, err := isko.Marshal(schemas[schemaRegistryID], v)
					if err != nil {
						b.Fatal(err)
					}
					_ = ConfluentFrame(schemaRegistryID, datum)
				}
			})

			benchTwmbSREncode(b, c, in)
		})
	}
}

// coerceJSON adapts v — the `any` tree json.Unmarshal produces — to the Go
// types hamba's and iskorotkov's Marshal require: every JSON number arrives as
// float64 regardless of the schema's declared width, and bytes arrive as a
// string. This is a minimal stand-in for the shim redpanda-data/connect's
// normalize_for_avro_schema.go used to provide; it does not attempt logical
// types, and it trusts the schema rather than re-deriving it, which a production
// normaliser handling arbitrary input could not do.
//
// It walks a hamba schema for both libraries. The fork's schema types are
// distinct Go types with the same accessors, so its own walker would be a
// line-for-line copy doing the same work.
func coerceJSON(s hamba.Schema, v any) (any, error) {
	switch t := s.(type) {
	case *hamba.RecordSchema:
		m, ok := v.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("record %s: got %T", t.FullName(), v)
		}
		out := make(map[string]any, len(m))
		for _, f := range t.Fields() {
			cv, err := coerceJSON(f.Type(), m[f.Name()])
			if err != nil {
				return nil, fmt.Errorf("%s.%s: %w", t.FullName(), f.Name(), err)
			}
			out[f.Name()] = cv
		}
		return out, nil
	case *hamba.UnionSchema:
		if v == nil {
			return nil, nil
		}
		for _, branch := range t.Types() {
			if branch.Type() == hamba.Null {
				continue
			}
			if cv, err := coerceJSON(branch, v); err == nil {
				return cv, nil
			}
		}
		return nil, fmt.Errorf("union %v: no branch accepts %T", t.Types(), v)
	case *hamba.ArraySchema:
		a, ok := v.([]any)
		if !ok {
			return nil, fmt.Errorf("array: got %T", v)
		}
		out := make([]any, len(a))
		for i, e := range a {
			cv, err := coerceJSON(t.Items(), e)
			if err != nil {
				return nil, err
			}
			out[i] = cv
		}
		return out, nil
	case *hamba.MapSchema:
		m, ok := v.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("map: got %T", v)
		}
		out := make(map[string]any, len(m))
		for k, e := range m {
			cv, err := coerceJSON(t.Values(), e)
			if err != nil {
				return nil, err
			}
			out[k] = cv
		}
		return out, nil
	case *hamba.EnumSchema:
		if _, ok := v.(string); !ok {
			return nil, fmt.Errorf("enum %s: got %T", t.FullName(), v)
		}
		return v, nil
	case *hamba.PrimitiveSchema:
		switch typ := t.Type(); typ {
		case hamba.Int, hamba.Long, hamba.Float, hamba.Double:
			f, ok := v.(float64)
			if !ok {
				return nil, fmt.Errorf("%s: got %T", typ, v)
			}
			switch typ {
			case hamba.Int:
				return int32(f), nil
			case hamba.Long:
				return int64(f), nil
			case hamba.Float:
				return float32(f), nil
			}
			return f, nil
		case hamba.Bytes:
			// goavro's TextualFromNative renders each byte as the code point of
			// the same value. A producer that base64-encodes bytes would need a
			// different rule.
			str, ok := v.(string)
			if !ok {
				return nil, fmt.Errorf("bytes: got %T", v)
			}
			out := make([]byte, 0, len(str))
			for _, r := range str {
				if r > 0xff {
					return nil, fmt.Errorf("bytes: code point %U out of range", r)
				}
				out = append(out, byte(r))
			}
			return out, nil
		}
	}
	return v, nil
}

func TestCoerceJSONBytes(t *testing.T) {
	schema := hamba.MustParse(`"bytes"`)
	got, err := coerceJSON(schema, "\u00ffA\u0080")
	if want := []byte{0xff, 'A', 0x80}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %x, %v; want %x", got, err, want)
	}
	if _, err := coerceJSON(schema, "\u0100"); err == nil {
		t.Error("a code point over 0xff is not a byte and must be rejected")
	}
}

// TestEncodeFromJSON checks that every JSON-to-binary path the SREncode families
// time produces bytes that decode back to the fixture value.
func TestEncodeFromJSON(t *testing.T) {
	for _, c := range Cases {
		in := newJSONInputs(t, c)
		var bare any
		if err := json.Unmarshal(in.bare, &bare); err != nil {
			t.Fatal(err)
		}
		coerced, err := coerceJSON(hamba.MustParse(c.SchemaJSON), bare)
		if err != nil {
			t.Fatalf("%s: coerceJSON: %v", c.Name, err)
		}
		schema := twmb.MustParse(c.SchemaJSON)
		goavroEncode := func(codec *goavro.Codec, text []byte) ([]byte, error) {
			datum, _, err := codec.NativeFromTextual(text)
			if err != nil {
				return nil, err
			}
			return codec.BinaryFromNative(nil, datum)
		}

		for _, p := range []struct {
			name   string
			encode func() ([]byte, error)
		}{
			{"goavro-plain", func() ([]byte, error) { return goavroEncode(in.plainCodec, in.wrapped) }},
			{"goavro-stdjson", func() ([]byte, error) { return goavroEncode(in.stdCodec, in.bare) }},
			{"hamba-coerced", func() ([]byte, error) { return hamba.Marshal(hamba.MustParse(c.SchemaJSON), coerced) }},
			{"iskorotkov-coerced", func() ([]byte, error) { return isko.Marshal(isko.MustParse(c.SchemaJSON), coerced) }},
			{"twmb-bare", func() ([]byte, error) { return schema.Encode(bare) }},
			{"twmb-wrapped", func() ([]byte, error) {
				var v any
				if err := schema.DecodeJSON(in.wrapped, &v, twmb.TaggedUnions()); err != nil {
					return nil, err
				}
				return schema.Encode(v)
			}},
		} {
			t.Run(c.Name+"/"+p.name, func(t *testing.T) {
				b, err := p.encode()
				if err != nil {
					t.Fatal(err)
				}
				got := c.NewTyped()
				if _, err := schema.Decode(b, got); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(got, c.Value) {
					t.Errorf("got %+v\nwant %+v", got, c.Value)
				}
			})
		}
	}
}

// BenchmarkSREncodeCoerced is BenchmarkSREncode's hamba/iskorotkov arms with
// coerceJSON run inside the timed loop instead of skipping, plus twmb unchanged
// as a control (both dialects, as in BenchmarkSREncode): twmb needs no shim.
// Comparing hamba/iskorotkov against twmb-bare here answers the migration
// question; the gap is the shim plus the difference between the encoders, not
// the shim alone.
func BenchmarkSREncodeCoerced(b *testing.B) {
	for _, c := range Cases {
		in := newJSONInputs(b, c)

		b.Run(c.Name, func(b *testing.B) {
			b.Run("hamba", func(b *testing.B) {
				schemas := map[uint32]hamba.Schema{schemaRegistryID: hamba.MustParse(c.SchemaJSON)}
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					schema := schemas[schemaRegistryID]
					var v any
					if err := json.Unmarshal(in.bare, &v); err != nil {
						b.Fatal(err)
					}
					cv, err := coerceJSON(schema, v)
					if err != nil {
						b.Fatal(err)
					}
					datum, err := hamba.Marshal(schema, cv)
					if err != nil {
						b.Fatal(err)
					}
					_ = ConfluentFrame(schemaRegistryID, datum)
				}
			})

			b.Run("iskorotkov", func(b *testing.B) {
				walked := hamba.MustParse(c.SchemaJSON)
				schemas := map[uint32]isko.Schema{schemaRegistryID: isko.MustParse(c.SchemaJSON)}
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					schema := schemas[schemaRegistryID]
					var v any
					if err := json.Unmarshal(in.bare, &v); err != nil {
						b.Fatal(err)
					}
					cv, err := coerceJSON(walked, v)
					if err != nil {
						b.Fatal(err)
					}
					datum, err := isko.Marshal(schema, cv)
					if err != nil {
						b.Fatal(err)
					}
					_ = ConfluentFrame(schemaRegistryID, datum)
				}
			})

			benchTwmbSREncode(b, c, in)
		})
	}
}

// BenchmarkDecodeStage splits goavro's two decode calls apart so the split
// between them is visible instead of folded into one BenchmarkSRDecode number,
// for both codec modes.
func BenchmarkDecodeStage(b *testing.B) {
	for _, c := range Cases {
		in := newJSONInputs(b, c)

		b.Run(c.Name, func(b *testing.B) {
			for _, mode := range []struct {
				name  string
				codec *goavro.Codec
			}{
				{"goavro-plain", in.plainCodec},
				{"goavro-stdjson", in.stdCodec},
			} {
				codec := mode.codec
				b.Run(mode.name+"-native", func(b *testing.B) {
					b.ReportAllocs()
					b.ResetTimer()
					for i := 0; i < b.N; i++ {
						if _, _, err := codec.NativeFromBinary(c.Payload); err != nil {
							b.Fatal(err)
						}
					}
				})

				b.Run(mode.name+"-textual", func(b *testing.B) {
					native, _, err := codec.NativeFromBinary(c.Payload)
					if err != nil {
						b.Fatal(err)
					}
					b.ReportAllocs()
					b.ResetTimer()
					for i := 0; i < b.N; i++ {
						if _, err := codec.TextualFromNative(nil, native); err != nil {
							b.Fatal(err)
						}
					}
				})
			}
		})
	}
}

package avrobench

import (
	"reflect"
	"testing"

	hamba "github.com/hamba/avro/v2"
	hambasoe "github.com/hamba/avro/v2/soe"
	isko "github.com/iskorotkov/avro/v2"
	iskosoe "github.com/iskorotkov/avro/v2/soe"
	goavro "github.com/linkedin/goavro/v2"
	twmb "github.com/twmb/avro"
)

const (
	hambaNoTextual = "hamba/avro v2.31.0 has no Avro JSON (textual) encoding: Marshal/Unmarshal only produce binary"
	iskoNoTextual  = "iskorotkov/avro is a hamba fork and carries the same gap: no Avro JSON (textual) encoding"
)

// codecSet is one schema compiled by every library, plus the fixture as each
// library's own dynamic decode returns it — none of them promises to accept
// another library's native shape on encode.
type codecSet struct {
	hamba  hamba.Schema
	isko   isko.Schema
	twmb   *twmb.Schema
	goavro *goavro.Codec

	hambaNative, iskoNative, twmbNative, goavroNative any
}

func newCodecSet(tb testing.TB, c Case) codecSet {
	tb.Helper()
	cs := codecSet{
		hamba: hamba.MustParse(c.SchemaJSON),
		isko:  isko.MustParse(c.SchemaJSON),
		twmb:  twmb.MustParse(c.SchemaJSON),
	}
	var err error
	if cs.goavro, err = goavro.NewCodec(c.SchemaJSON); err != nil {
		tb.Fatal(err)
	}
	if err := hamba.Unmarshal(cs.hamba, c.Payload, &cs.hambaNative); err != nil {
		tb.Fatal(err)
	}
	if err := isko.Unmarshal(cs.isko, c.Payload, &cs.iskoNative); err != nil {
		tb.Fatal(err)
	}
	if _, err := cs.twmb.Decode(c.Payload, &cs.twmbNative); err != nil {
		tb.Fatal(err)
	}
	if cs.goavroNative, _, err = cs.goavro.NativeFromBinary(c.Payload); err != nil {
		tb.Fatal(err)
	}
	return cs
}

// textual returns the fixture in Avro's JSON encoding. TaggedUnions gives the
// {"branch": value} envelope the spec asks for, the only form goavro reads.
func (cs codecSet) textual(tb testing.TB, c Case) []byte {
	tb.Helper()
	b, err := cs.twmb.EncodeJSON(c.Value, twmb.TaggedUnions())
	if err != nil {
		tb.Fatal(err)
	}
	return b
}

// singleObject returns c.Payload behind the single-object header: the
// 0xC3 0x01 magic plus an 8-byte CRC-64-AVRO schema fingerprint.
func (cs codecSet) singleObject(tb testing.TB, c Case) []byte {
	tb.Helper()
	const headerLen = 10
	b, err := cs.goavro.SingleFromNative(nil, cs.goavroNative)
	if err != nil {
		tb.Fatal(err)
	}
	return append(b[:headerLen:headerLen], c.Payload...)
}

// BenchmarkEncodingDecode covers the three wire encodings bento's
// internal/impl/avro/processor.go asks goavro for: binary (the baseline
// every other benchmark in this repo already measures), textual (Avro JSON,
// goavro.NativeFromTextual) and single-object (goavro.NativeFromSingle).
// Within an encoding every library reads the same bytes.
//
// Every arm is measured under both "typed" (decode into a Go struct) and
// "dynamic" (decode into map[string]any). goavro has no typed struct mode at
// all, so its typed arm is a Skip, not an omission: putting goavro's only mode
// in the same row as hamba/iskorotkov/twmb's typed numbers is exactly the
// "different work, same table" comparison this repo exists to call out (see
// README's account of the benchmark that circulates today), so typed and
// dynamic never share a row here. Where an encoding itself is missing
// (hamba/iskorotkov have no textual mode), both modes Skip with the same reason.
func BenchmarkEncodingDecode(b *testing.B) {
	for _, c := range Cases {
		b.Run(c.Name, func(b *testing.B) {
			cs := newCodecSet(b, c)

			b.Run("binary", func(b *testing.B) {
				b.Run("typed", func(b *testing.B) { benchTypedDecode(b, c) })
				b.Run("dynamic", func(b *testing.B) { benchDynamicDecode(b, c) })
			})

			b.Run("textual", func(b *testing.B) {
				payload := cs.textual(b, c)

				b.Run("typed", func(b *testing.B) {
					b.Run("hamba", func(b *testing.B) {
						b.Skip(hambaNoTextual)
					})

					b.Run("iskorotkov", func(b *testing.B) {
						b.Skip(iskoNoTextual)
					})

					b.Run("twmb", func(b *testing.B) {
						b.ReportAllocs()
						b.ResetTimer()
						for i := 0; i < b.N; i++ {
							if err := cs.twmb.DecodeJSON(payload, c.NewTyped(), twmb.TaggedUnions()); err != nil {
								b.Fatal(err)
							}
						}
					})

					b.Run("goavro", func(b *testing.B) {
						b.Skip(noTypedMode)
					})
				})

				b.Run("dynamic", func(b *testing.B) {
					b.Run("hamba", func(b *testing.B) {
						b.Skip(hambaNoTextual)
					})

					b.Run("iskorotkov", func(b *testing.B) {
						b.Skip(iskoNoTextual)
					})

					b.Run("twmb", func(b *testing.B) {
						b.ReportAllocs()
						b.ResetTimer()
						for i := 0; i < b.N; i++ {
							var out any
							if err := cs.twmb.DecodeJSON(payload, &out, twmb.TaggedUnions()); err != nil {
								b.Fatal(err)
							}
						}
					})

					b.Run("goavro", func(b *testing.B) {
						b.ReportAllocs()
						b.ResetTimer()
						for i := 0; i < b.N; i++ {
							if _, _, err := cs.goavro.NativeFromTextual(payload); err != nil {
								b.Fatal(err)
							}
						}
					})
				})
			})

			b.Run("single-object", func(b *testing.B) {
				payload := cs.singleObject(b, c)

				b.Run("typed", func(b *testing.B) {
					b.Run("hamba", func(b *testing.B) {
						codec, err := hambasoe.NewCodec(cs.hamba)
						if err != nil {
							b.Fatal(err)
						}
						b.ReportAllocs()
						b.ResetTimer()
						for i := 0; i < b.N; i++ {
							if err := codec.Decode(payload, c.NewTyped()); err != nil {
								b.Fatal(err)
							}
						}
					})

					b.Run("iskorotkov", func(b *testing.B) {
						codec, err := iskosoe.NewCodec(cs.isko)
						if err != nil {
							b.Fatal(err)
						}
						b.ReportAllocs()
						b.ResetTimer()
						for i := 0; i < b.N; i++ {
							if err := codec.Decode(payload, c.NewTyped()); err != nil {
								b.Fatal(err)
							}
						}
					})

					b.Run("twmb", func(b *testing.B) {
						b.ReportAllocs()
						b.ResetTimer()
						for i := 0; i < b.N; i++ {
							if _, err := cs.twmb.DecodeSingleObject(payload, c.NewTyped()); err != nil {
								b.Fatal(err)
							}
						}
					})

					b.Run("goavro", func(b *testing.B) {
						b.Skip(noTypedMode)
					})
				})

				b.Run("dynamic", func(b *testing.B) {
					b.Run("hamba", func(b *testing.B) {
						codec, err := hambasoe.NewCodec(cs.hamba)
						if err != nil {
							b.Fatal(err)
						}
						b.ReportAllocs()
						b.ResetTimer()
						for i := 0; i < b.N; i++ {
							var out any
							if err := codec.Decode(payload, &out); err != nil {
								b.Fatal(err)
							}
						}
					})

					b.Run("iskorotkov", func(b *testing.B) {
						codec, err := iskosoe.NewCodec(cs.isko)
						if err != nil {
							b.Fatal(err)
						}
						b.ReportAllocs()
						b.ResetTimer()
						for i := 0; i < b.N; i++ {
							var out any
							if err := codec.Decode(payload, &out); err != nil {
								b.Fatal(err)
							}
						}
					})

					b.Run("twmb", func(b *testing.B) {
						b.ReportAllocs()
						b.ResetTimer()
						for i := 0; i < b.N; i++ {
							var out any
							if _, err := cs.twmb.DecodeSingleObject(payload, &out); err != nil {
								b.Fatal(err)
							}
						}
					})

					b.Run("goavro", func(b *testing.B) {
						b.ReportAllocs()
						b.ResetTimer()
						for i := 0; i < b.N; i++ {
							if _, _, err := cs.goavro.NativeFromSingle(payload); err != nil {
								b.Fatal(err)
							}
						}
					})
				})
			})
		})
	}
}

// TestEncodingDecodeValues checks that the textual and single-object arms above
// read the same record out of the shared bytes as the binary path does.
func TestEncodingDecodeValues(t *testing.T) {
	for _, c := range Cases {
		cs := newCodecSet(t, c)
		text, single := cs.textual(t, c), cs.singleObject(t, c)
		hambaSOE, err := hambasoe.NewCodec(cs.hamba)
		if err != nil {
			t.Fatal(err)
		}
		iskoSOE, err := iskosoe.NewCodec(cs.isko)
		if err != nil {
			t.Fatal(err)
		}

		typed := func(decode func(dst any) error) func() (any, error) {
			return func() (any, error) {
				dst := c.NewTyped()
				return dst, decode(dst)
			}
		}
		for _, p := range []struct {
			name   string
			want   any
			decode func() (any, error)
		}{
			{"textual/twmb", c.Value, typed(func(dst any) error { return cs.twmb.DecodeJSON(text, dst, twmb.TaggedUnions()) })},
			{"textual/goavro", cs.goavroNative, func() (any, error) {
				v, _, err := cs.goavro.NativeFromTextual(text)
				return v, err
			}},
			{"single-object/hamba", c.Value, typed(func(dst any) error { return hambaSOE.Decode(single, dst) })},
			{"single-object/iskorotkov", c.Value, typed(func(dst any) error { return iskoSOE.Decode(single, dst) })},
			{"single-object/twmb", c.Value, typed(func(dst any) error {
				_, err := cs.twmb.DecodeSingleObject(single, dst)
				return err
			})},
			{"single-object/goavro", cs.goavroNative, func() (any, error) {
				v, _, err := cs.goavro.NativeFromSingle(single)
				return v, err
			}},
		} {
			t.Run(c.Name+"/"+p.name, func(t *testing.T) {
				got, err := p.decode()
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(got, p.want) {
					t.Errorf("got %+v\nwant %+v", got, p.want)
				}
			})
		}
	}
}

// sources is the value each library encodes in one mode.
type sources struct{ hamba, isko, twmb, goavro any }

// eachSource runs arms once under "typed", encoding the fixture struct, and once
// under "dynamic", encoding each library's own native value.
func eachSource(b *testing.B, c Case, cs codecSet, arms func(b *testing.B, src sources, typed bool)) {
	b.Run("typed", func(b *testing.B) {
		arms(b, sources{hamba: c.Value, isko: c.Value, twmb: c.Value}, true)
	})
	b.Run("dynamic", func(b *testing.B) {
		arms(b, sources{cs.hambaNative, cs.iskoNative, cs.twmbNative, cs.goavroNative}, false)
	})
}

// BenchmarkEncodingEncode is the write side of BenchmarkEncodingDecode: same
// three encodings, same typed/dynamic split, same Skip convention for arms a
// library cannot do.
func BenchmarkEncodingEncode(b *testing.B) {
	for _, c := range Cases {
		b.Run(c.Name, func(b *testing.B) {
			cs := newCodecSet(b, c)

			b.Run("binary", func(b *testing.B) {
				eachSource(b, c, cs, func(b *testing.B, src sources, typed bool) {
					b.Run("hamba", func(b *testing.B) {
						b.ReportAllocs()
						b.ResetTimer()
						for i := 0; i < b.N; i++ {
							if _, err := hamba.Marshal(cs.hamba, src.hamba); err != nil {
								b.Fatal(err)
							}
						}
					})

					b.Run("iskorotkov", func(b *testing.B) {
						b.ReportAllocs()
						b.ResetTimer()
						for i := 0; i < b.N; i++ {
							if _, err := isko.Marshal(cs.isko, src.isko); err != nil {
								b.Fatal(err)
							}
						}
					})

					b.Run("twmb", func(b *testing.B) {
						b.ReportAllocs()
						b.ResetTimer()
						for i := 0; i < b.N; i++ {
							if _, err := cs.twmb.Encode(src.twmb); err != nil {
								b.Fatal(err)
							}
						}
					})

					b.Run("goavro", func(b *testing.B) {
						if typed {
							b.Skip(noTypedMode)
						}
						b.ReportAllocs()
						b.ResetTimer()
						for i := 0; i < b.N; i++ {
							if _, err := cs.goavro.BinaryFromNative(nil, src.goavro); err != nil {
								b.Fatal(err)
							}
						}
					})
				})
			})

			b.Run("textual", func(b *testing.B) {
				eachSource(b, c, cs, func(b *testing.B, src sources, typed bool) {
					b.Run("hamba", func(b *testing.B) {
						b.Skip(hambaNoTextual)
					})

					b.Run("iskorotkov", func(b *testing.B) {
						b.Skip(iskoNoTextual)
					})

					b.Run("twmb", func(b *testing.B) {
						b.ReportAllocs()
						b.ResetTimer()
						for i := 0; i < b.N; i++ {
							if _, err := cs.twmb.EncodeJSON(src.twmb, twmb.TaggedUnions()); err != nil {
								b.Fatal(err)
							}
						}
					})

					b.Run("goavro", func(b *testing.B) {
						if typed {
							b.Skip(noTypedMode)
						}
						b.ReportAllocs()
						b.ResetTimer()
						for i := 0; i < b.N; i++ {
							if _, err := cs.goavro.TextualFromNative(nil, src.goavro); err != nil {
								b.Fatal(err)
							}
						}
					})
				})
			})

			// hamba's soe.Codec.Encode can return a buffer the next call overwrites
			// (TestFeatureParity/single_object_encode_ownership). Every payload here
			// is too large for that, so each call allocates.
			b.Run("single-object", func(b *testing.B) {
				eachSource(b, c, cs, func(b *testing.B, src sources, typed bool) {
					b.Run("hamba", func(b *testing.B) {
						codec, err := hambasoe.NewCodec(cs.hamba)
						if err != nil {
							b.Fatal(err)
						}
						b.ReportAllocs()
						b.ResetTimer()
						for i := 0; i < b.N; i++ {
							if _, err := codec.Encode(src.hamba); err != nil {
								b.Fatal(err)
							}
						}
					})

					b.Run("iskorotkov", func(b *testing.B) {
						codec, err := iskosoe.NewCodec(cs.isko)
						if err != nil {
							b.Fatal(err)
						}
						b.ReportAllocs()
						b.ResetTimer()
						for i := 0; i < b.N; i++ {
							if _, err := codec.Encode(src.isko); err != nil {
								b.Fatal(err)
							}
						}
					})

					b.Run("twmb", func(b *testing.B) {
						b.ReportAllocs()
						b.ResetTimer()
						for i := 0; i < b.N; i++ {
							if _, err := cs.twmb.AppendSingleObject(nil, src.twmb); err != nil {
								b.Fatal(err)
							}
						}
					})

					b.Run("goavro", func(b *testing.B) {
						if typed {
							b.Skip(noTypedMode)
						}
						b.ReportAllocs()
						b.ResetTimer()
						for i := 0; i < b.N; i++ {
							if _, err := cs.goavro.SingleFromNative(nil, src.goavro); err != nil {
								b.Fatal(err)
							}
						}
					})
				})
			})
		})
	}
}

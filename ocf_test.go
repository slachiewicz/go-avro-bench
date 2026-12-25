package avrobench

import (
	"bytes"
	"compress/flate"
	"errors"
	"io"
	"reflect"
	"slices"
	"testing"

	hamba "github.com/hamba/avro/v2"
	hambaocf "github.com/hamba/avro/v2/ocf"
	isko "github.com/iskorotkov/avro/v2"
	iskoocf "github.com/iskorotkov/avro/v2/ocf"
	goavro "github.com/linkedin/goavro/v2"
	twmb "github.com/twmb/avro"
	twmbocf "github.com/twmb/avro/ocf"
)

// ocfRecords is how many records go into the container BenchmarkOCFWrite
// builds and BenchmarkOCFRead consumes. Object Container Files are a batch
// format — nothing opens one to hold a single record — so b.N here times
// whole-container operations; ns/op and allocs/op are the cost of N records,
// not of one, and MB/s counts uncompressed payload bytes, the same for every
// library. The records are copies of one value, so they compress far better than
// real data: compare codecs here, not compression ratios.
const ocfRecords = 1000

// ocfBlockRecords is how many records every library puts in a block. The
// defaults differ — 100 records in hamba and iskorotkov, 64 KiB in twmb, one
// block per Append in goavro — and each block costs a compressor run, so leaving
// them alone would compare block sizes instead of codecs.
const ocfBlockRecords = 100

// ocfCodecs are the compression codecs all four libraries happen to support
// in common. Unlike the encodings in encodings_test.go, none of these need a
// Skip anywhere below — that uniformity is itself a finding, not an omission.
var ocfCodecs = []string{"null", "deflate", "snappy"}

// buildHambaOCF encodes n copies of v into an in-memory OCF container. v is a
// typed struct for the "typed" arms and, for "dynamic", an any holding the
// shape hamba's own dynamic decode produces — the Encoder accepts both the
// same way Marshal does.
func buildHambaOCF(schema hamba.Schema, v any, codecName string, n int) ([]byte, error) {
	var buf bytes.Buffer
	enc, err := hambaocf.NewEncoderWithSchema(schema, &buf,
		hambaocf.WithCodec(hambaocf.CodecName(codecName)), hambaocf.WithBlockLength(ocfBlockRecords))
	if err != nil {
		return nil, err
	}
	for i := 0; i < n; i++ {
		if err := enc.Encode(v); err != nil {
			return nil, err
		}
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// buildIskoOCF is buildHambaOCF's iskorotkov/avro equivalent; the two forks
// share the same ocf package shape.
func buildIskoOCF(schema isko.Schema, v any, codecName string, n int) ([]byte, error) {
	var buf bytes.Buffer
	enc, err := iskoocf.NewEncoderWithSchema(schema, &buf,
		iskoocf.WithCodec(iskoocf.CodecName(codecName)), iskoocf.WithBlockLength(ocfBlockRecords))
	if err != nil {
		return nil, err
	}
	for i := 0; i < n; i++ {
		if err := enc.Encode(v); err != nil {
			return nil, err
		}
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// buildTwmbOCF encodes n copies of v into an in-memory OCF container. null is
// twmb/avro's default codec, so it needs no WithCodec option; deflate is
// given flate.DefaultCompression to match the level hamba, iskorotkov and
// goavro all default to below.
func buildTwmbOCF(schema *twmb.Schema, v any, codecName string, n int) ([]byte, error) {
	opts := []twmbocf.WriterOpt{twmbocf.WithBlockCount(ocfBlockRecords)}
	switch codecName {
	case "deflate":
		opts = append(opts, twmbocf.WithCodec(twmbocf.DeflateCodec(flate.DefaultCompression)))
	case "snappy":
		opts = append(opts, twmbocf.WithCodec(twmbocf.SnappyCodec()))
	}
	var buf bytes.Buffer
	w, err := twmbocf.NewWriter(&buf, schema, opts...)
	if err != nil {
		return nil, err
	}
	for i := 0; i < n; i++ {
		if err := w.Encode(v); err != nil {
			return nil, err
		}
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// buildGoavroOCF encodes n copies of native into an in-memory OCF container.
// goavro has no typed struct mode, so native is the native value the
// fixture's own binary payload decodes to, not the typed Case.Value.
// Each OCFWriter.Append call writes one block, unlike the per-record Encode loop
// the other three use.
func buildGoavroOCF(codec *goavro.Codec, native any, codecName string, n int) ([]byte, error) {
	var buf bytes.Buffer
	w, err := goavro.NewOCFWriter(goavro.OCFConfig{
		W:               &buf,
		Codec:           codec,
		CompressionName: codecName,
	})
	if err != nil {
		return nil, err
	}
	for block := range slices.Chunk(slices.Repeat([]any{native}, n), ocfBlockRecords) {
		if err := w.Append(block); err != nil {
			return nil, err
		}
	}
	return buf.Bytes(), nil
}

// ocfWriters returns one container builder per library for a mode; goavro is
// absent from the typed set.
func ocfWriters(cs codecSet, src sources, typed bool) map[string]func(codecName string) ([]byte, error) {
	w := map[string]func(string) ([]byte, error){
		"hamba":      func(name string) ([]byte, error) { return buildHambaOCF(cs.hamba, src.hamba, name, ocfRecords) },
		"iskorotkov": func(name string) ([]byte, error) { return buildIskoOCF(cs.isko, src.isko, name, ocfRecords) },
		"twmb":       func(name string) ([]byte, error) { return buildTwmbOCF(cs.twmb, src.twmb, name, ocfRecords) },
	}
	if !typed {
		w["goavro"] = func(name string) ([]byte, error) { return buildGoavroOCF(cs.goavro, src.goavro, name, ocfRecords) }
	}
	return w
}

// BenchmarkOCFWrite writes ocfRecords copies of a Case into an in-memory OCF
// container, per library and compression codec, under both "typed" (encode
// from a Go struct) and "dynamic" (encode from a native value). goavro only ever
// has the dynamic path, so its typed arm Skips rather than leaving goavro
// implicitly compared against the other three's typed numbers — see
// BenchmarkEncodingDecode's doc comment for why that distinction matters in this
// repo specifically.
func BenchmarkOCFWrite(b *testing.B) {
	for _, c := range Cases {
		b.Run(c.Name, func(b *testing.B) {
			cs := newCodecSet(b, c)
			for _, codecName := range ocfCodecs {
				b.Run(codecName, func(b *testing.B) {
					eachSource(b, c, cs, func(b *testing.B, src sources, typed bool) {
						writers := ocfWriters(cs, src, typed)
						for _, lib := range libs {
							b.Run(lib, func(b *testing.B) {
								write, ok := writers[lib]
								if !ok {
									b.Skip(noTypedMode)
								}
								b.SetBytes(int64(ocfRecords * len(c.Payload)))
								b.ReportAllocs()
								for i := 0; i < b.N; i++ {
									if _, err := write(codecName); err != nil {
										b.Fatal(err)
									}
								}
							})
						}
					})
				})
			}
		})
	}
}

// ocfReaders read a whole container and return the record count. next supplies
// the destination for each record; goavro ignores it and returns its own maps.
var ocfReaders = map[string]func(container []byte, next func() any) (int, error){
	"hamba": func(container []byte, next func() any) (int, error) {
		dec, err := hambaocf.NewDecoder(bytes.NewReader(container))
		if err != nil {
			return 0, err
		}
		n := 0
		for ; dec.HasNext(); n++ {
			if err := dec.Decode(next()); err != nil {
				return n, err
			}
		}
		return n, dec.Error()
	},
	"iskorotkov": func(container []byte, next func() any) (int, error) {
		dec, err := iskoocf.NewDecoder(bytes.NewReader(container))
		if err != nil {
			return 0, err
		}
		n := 0
		for ; dec.HasNext(); n++ {
			if err := dec.Decode(next()); err != nil {
				return n, err
			}
		}
		return n, dec.Error()
	},
	"twmb": func(container []byte, next func() any) (int, error) {
		r, err := twmbocf.NewReader(bytes.NewReader(container))
		if err != nil {
			return 0, err
		}
		for n := 0; ; n++ {
			if err := r.Decode(next()); errors.Is(err, io.EOF) {
				return n, nil
			} else if err != nil {
				return n, err
			}
		}
	},
	"goavro": func(container []byte, _ func() any) (int, error) {
		r, err := goavro.NewOCFReader(bytes.NewReader(container))
		if err != nil {
			return 0, err
		}
		n := 0
		for ; r.Scan(); n++ {
			if _, err := r.Read(); err != nil {
				return n, err
			}
		}
		return n, r.Err()
	},
}

// BenchmarkOCFRead reads all ocfRecords records back out of a container built
// once per compression codec, outside the timed loop, and shared by every
// library. "typed" decodes into a Go struct; "dynamic" decodes into
// map[string]any. goavro only ever has the dynamic path, so its typed arm Skips.
func BenchmarkOCFRead(b *testing.B) {
	for _, c := range Cases {
		b.Run(c.Name, func(b *testing.B) {
			for _, codecName := range ocfCodecs {
				container, err := buildHambaOCF(hamba.MustParse(c.SchemaJSON), c.Value, codecName, ocfRecords)
				if err != nil {
					b.Fatal(err)
				}
				b.Run(codecName, func(b *testing.B) {
					for _, mode := range []struct {
						name string
						next func() any
					}{
						{"typed", c.NewTyped},
						{"dynamic", func() any { return new(any) }},
					} {
						b.Run(mode.name, func(b *testing.B) {
							for _, lib := range libs {
								b.Run(lib, func(b *testing.B) {
									if mode.name == "typed" && lib == "goavro" {
										b.Skip(noTypedMode)
									}
									read := ocfReaders[lib]
									b.SetBytes(int64(ocfRecords * len(c.Payload)))
									b.ReportAllocs()
									for i := 0; i < b.N; i++ {
										if n, err := read(container, mode.next); err != nil || n != ocfRecords {
											b.Fatalf("read %d of %d records: %v", n, ocfRecords, err)
										}
									}
								})
							}
						})
					}
				})
			}
		})
	}
}

// TestOCFRoundTrip checks that every writer's container holds ocfRecords copies
// of the fixture, in blocks of ocfBlockRecords, and that every reader reads the
// shared container to the end.
func TestOCFRoundTrip(t *testing.T) {
	for _, c := range Cases {
		cs := newCodecSet(t, c)
		dynamic := sources{cs.hambaNative, cs.iskoNative, cs.twmbNative, cs.goavroNative}
		for _, codecName := range ocfCodecs {
			for lib, write := range ocfWriters(cs, dynamic, false) {
				t.Run(c.Name+"/"+codecName+"/"+lib, func(t *testing.T) {
					container, err := write(codecName)
					if err != nil {
						t.Fatal(err)
					}
					// The sync marker ends the header and every block.
					marker := container[len(container)-16:]
					if got, want := bytes.Count(container, marker)-1, ocfRecords/ocfBlockRecords; got != want {
						t.Errorf("%d blocks, want %d", got, want)
					}
					var records []any
					n, err := ocfReaders["twmb"](container, func() any {
						records = append(records, c.NewTyped())
						return records[len(records)-1]
					})
					if err != nil || n != ocfRecords {
						t.Fatalf("read %d of %d records: %v", n, ocfRecords, err)
					}
					for i, got := range records[:n] {
						if !reflect.DeepEqual(got, c.Value) {
							t.Fatalf("record %d: got %+v\nwant %+v", i, got, c.Value)
						}
					}
				})
			}
			container, err := buildHambaOCF(cs.hamba, c.Value, codecName, ocfRecords)
			if err != nil {
				t.Fatal(err)
			}
			for _, lib := range libs {
				if n, err := ocfReaders[lib](container, func() any { return new(any) }); err != nil || n != ocfRecords {
					t.Errorf("%s/%s/%s: read %d of %d records: %v", c.Name, codecName, lib, n, ocfRecords, err)
				}
			}
		}
	}
}

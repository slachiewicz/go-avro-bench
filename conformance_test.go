package avrobench

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"testing"

	hamba "github.com/hamba/avro/v2"
	isko "github.com/iskorotkov/avro/v2"
	twmb "github.com/twmb/avro"
)

func decodeDynamic(t *testing.T, lib, schemaJSON string, payload []byte) any {
	t.Helper()
	out, err := probeDynamic(lib, schemaJSON, payload)
	if err != nil {
		t.Fatalf("%s: %v", lib, err)
	}
	return out
}

var libs = []string{"hamba", "iskorotkov", "twmb", "goavro"}

// TestDynamicShapes records what each codec hands back for the same bytes.
// The values are not required to be identical — they are not — and the
// differences are the point: swapping codecs under a schema-driven pipeline
// changes the value users see, not just the time it takes to produce it.
func TestDynamicShapes(t *testing.T) {
	for _, c := range Cases {
		t.Run(c.Name, func(t *testing.T) {
			for _, lib := range libs {
				got := decodeDynamic(t, lib, c.SchemaJSON, c.Payload)
				m, ok := got.(map[string]any)
				if !ok {
					t.Errorf("%s: decoded to %T, not a record", lib, got)
					continue
				}
				for _, k := range slices.Sorted(maps.Keys(m)) {
					logField(t, lib, k, m[k])
				}
			}
		})
	}
}

// summarise prints maps in full, because goavro names a union branch in the key.
func summarise(v any) string {
	switch t := v.(type) {
	case []byte:
		return fmt.Sprintf("%d bytes", len(t))
	case []any:
		return fmt.Sprintf("slice of %d", len(t))
	default:
		return fmt.Sprintf("%v", v)
	}
}

// structCodecs are the codecs with a typed mode. decode returns the bytes it did
// not consume.
var structCodecs = []struct {
	lib    string
	encode func(schemaJSON string, v any) ([]byte, error)
	decode func(schemaJSON string, b []byte, dst any) (rest []byte, err error)
}{
	{
		"hamba",
		func(s string, v any) ([]byte, error) { return hamba.Marshal(hamba.MustParse(s), v) },
		func(s string, b []byte, dst any) ([]byte, error) {
			return nil, hamba.Unmarshal(hamba.MustParse(s), b, dst)
		},
	},
	{
		"iskorotkov",
		func(s string, v any) ([]byte, error) { return isko.Marshal(isko.MustParse(s), v) },
		func(s string, b []byte, dst any) ([]byte, error) {
			return nil, isko.Unmarshal(isko.MustParse(s), b, dst)
		},
	},
	{
		"twmb",
		func(s string, v any) ([]byte, error) { return twmb.MustParse(s).Encode(v) },
		func(s string, b []byte, dst any) ([]byte, error) { return twmb.MustParse(s).Decode(b, dst) },
	},
}

// TestDecodeTypedValues checks that each struct codec reads the fixture value
// back from the shared payload, so the typed benchmarks time correct decodes.
func TestDecodeTypedValues(t *testing.T) {
	for _, c := range Cases {
		for _, sc := range structCodecs {
			t.Run(c.Name+"/"+sc.lib, func(t *testing.T) {
				got := c.NewTyped()
				if _, err := sc.decode(c.SchemaJSON, c.Payload, got); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(got, c.Value) {
					t.Errorf("got %+v\nwant %+v", got, c.Value)
				}
			})
		}
	}
}

// TestRoundTripTyped re-encodes the fixture value with each struct-mode codec
// and checks the result decodes back to the same value with no bytes left over.
// Byte equality is the wrong assertion: Avro leaves the block byte-count optional
// on arrays and maps, so two spec-valid encoders disagree on length, and Go map
// iteration order makes map blocks non-deterministic within one encoder.
func TestRoundTripTyped(t *testing.T) {
	for _, c := range Cases {
		for _, sc := range structCodecs {
			t.Run(c.Name+"/"+sc.lib, func(t *testing.T) {
				b, err := sc.encode(c.SchemaJSON, c.Value)
				if err != nil {
					t.Fatal(err)
				}
				got := c.NewTyped()
				// twmb is the reader because it reports leftover bytes.
				rest, err := twmb.MustParse(c.SchemaJSON).Decode(b, got)
				if err != nil {
					t.Fatalf("output does not decode: %v", err)
				}
				if len(rest) != 0 {
					t.Errorf("%d bytes left over", len(rest))
				}
				if !reflect.DeepEqual(got, c.Value) {
					t.Errorf("round trip changed the value\n got %+v\nwant %+v", got, c.Value)
				}
			})
		}
	}
}

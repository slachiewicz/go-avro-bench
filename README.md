# go-avro-bench

> **Work in progress — a proof of concept, not official results.**
>
> A working draft, published so the method can be argued with. The harness is
> young, the numbers come from one laptop under load, and conclusions have
> already been overturned during the writing. Do not cite anything here as settled. If a number matters to you,
> re-run it: `make bench && make stat`.

Comparing Go Avro codecs on equal terms, to pick one deliberately.

Companion to [ANALYSIS.md](ANALYSIS.md), which covers who depends on which
library, what the `hamba/avro` archival did to the ecosystem, and the one
behavioural difference that constrains any migration regardless of speed.

## Why not use the existing numbers

The table that circulates for Go Avro comes from
[`nrwiersma/avro-benchmarks`](https://github.com/nrwiersma/avro-benchmarks). Three
things about it:

- **Same author as the winner.** `nrwiersma` owns both that repo and
  `hamba/avro`. The repo is archived; last push 2023-07-27, results reported on
  Go 1.20.
- **The decode loops do different work.** hamba allocates its destination struct
  once, before `b.ResetTimer()`, and refills it every iteration — including the
  inner slice's backing array. goavro calls `NativeFromBinary`, building a fresh
  `map[string]any` tree each pass. `4 allocs / 64 B` against `35 allocs / 1688 B`
  is largely *reuse a struct* versus *build a map*, and a pipeline that keeps its
  decoded values never gets the first deal.
- **One narrow schema.** Five scalars plus an array of nested records. No unions,
  maps, enums or logical types — exactly the features that separate codecs.

hamba is genuinely fast, and reuse does not explain all of 287.9 ns against
1026 ns. The direction holds; the magnitude does not transfer to a consumer that
needs dynamic output.

## What this harness does differently

**Fresh destination every iteration.** `BenchmarkDecodeTyped` allocates through
`Case.NewTyped()` inside the loop. `BenchmarkDecodeTypedReused` keeps the old
behaviour so the gap is visible and labelled rather than silently folded into a
comparison.

**Dynamic and typed measured apart.** `BenchmarkDecodeDynamic` decodes into
`any`; `BenchmarkDecodeTyped` into a struct. goavro has no struct mode, so its
typed arms are skipped with that reason — an API difference reported as one, not
smuggled into a single ranking.

**Schemas that exercise the divergences.** `flat` (primitives), `nested`
(the `nrwiersma` record, for continuity), `union` (nullable unions, enum,
map, array, bytes — the shape Confluent schema-registry traffic takes) and `wide`
(44 fields, mostly nullable unions).

**Schema compilation timed separately.** `BenchmarkParse`, because a pipeline
caching one codec per schema and a pipeline compiling per message have different
costs.

**One payload, every decoder.** Fixtures are encoded once, and
`TestDecodeTypedValues` checks that each struct-mode codec reads the original
value back from those bytes. `TestRoundTripTyped` checks that what each one
writes decodes to the same value. It does not compare bytes: array and map
blocks have more than one valid encoding.

## Libraries

| Import path | Mode |
| --- | --- |
| `github.com/hamba/avro/v2` | dynamic + typed — archived, baseline |
| `github.com/iskorotkov/avro/v2` | dynamic + typed — maintained fork of hamba |
| `github.com/twmb/avro` | dynamic + typed |
| `github.com/linkedin/goavro/v2` | dynamic only |

Not included, with reasons: `actgardner/gogen-avro` needs a code-generation step
and is dormant since 2024; `heetch/avro` is code-generation plus a type registry,
a different integration model; `go-avro/avro` and `khezen/avro` are unmaintained.
`gogen-avro` is the strongest of these and is the obvious next addition if a
build step is acceptable.

## Running

```sh
make bench      # -count=10 into bench.txt
make stat       # benchstat over the result
make test       # conformance and round-trip
make shapes     # print what each codec returns for the same bytes
```

Report the Go version and machine alongside any numbers. These are allocation
and latency measurements on one box; `allocs/op` is stable and comparable,
`ns/op` needs a quiet machine before it means anything.

## Results

[RESULTS.md](RESULTS.md). The short version: for dynamic decoding — the mode a
schema-driven pipeline runs in — goavro is 3.3× faster than hamba on primitives,
2.7× on nested records and 1.3× on unions. twmb overtakes goavro once unions
appear, and wins the full binary-to-JSON path on every schema. The published ranking inverts once both codecs are asked for the
same output shape, because it compares hamba's typed path against goavro's
dynamic one.

`bench.txt` is generated, not committed.

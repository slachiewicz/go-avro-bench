GO ?= go
COUNT ?= 10
SHELL := /bin/bash

.PHONY: bench stat test shapes tidy clean

bench:
	set -o pipefail; $(GO) test -run '^$$' -bench . -benchmem -count=$(COUNT) . | tee bench.txt

# The library is the last part of each benchmark name. benchstat pivots only on
# key=value parts, so name it lib= first.
stat: bench.txt
	sed -E 's#^(Benchmark[^[:space:]]*)/([^/[:space:]]+)(-[0-9]+)([[:space:]])#\1/lib=\2\3\4#' bench.txt | \
		$(GO) run golang.org/x/perf/cmd/benchstat@latest -col /lib -

test:
	$(GO) test ./...

shapes:
	$(GO) test -run TestDynamicShapes -v .

tidy:
	$(GO) mod tidy

clean:
	rm -f bench.txt

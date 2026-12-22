.PHONY: test testsum fmt bench bench-sync lint hooks

test:
	go test -race ./...

testsum:
	gotestsum --format pkgname-and-test-fails --format-hide-empty-pkg -- -short -race ./...

fmt:
	go fmt ./...

bench:
	go test -run='^$$' -bench=. -benchmem ./...

# Sync-put benchmark as a table: writers, ops, ms per op, ops per second.
bench-sync:
	@go test -run='^$$' -bench=SegmentStorePutSync -benchtime=300x ./bench | \
		grep Benchmark | \
		awk '{printf "%-14s %5s ops %8.2f ms/op %7.0f ops/s\n", $$1, $$2, $$3/1e6, 1e9/$$3}' | \
		sed 's/BenchmarkSegmentStorePutSync\///'

lint:
	golangci-lint run

hooks:
	git config core.hooksPath .githooks

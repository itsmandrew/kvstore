.PHONY: test testsum fmt bench lint

test:
	go test -race ./...

testsum:
	gotestsum --format pkgname-and-test-fails --format-hide-empty-pkg -- -race ./...

fmt:
	go fmt ./...

bench:
	go test -run='^$$' -bench=. -benchmem ./...

lint:
	golangci-lint run

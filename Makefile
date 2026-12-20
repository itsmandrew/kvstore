.PHONY: test testsum fmt bench lint hooks

test:
	go test -race ./...

testsum:
	gotestsum --format pkgname-and-test-fails --format-hide-empty-pkg -- -short -race ./...

fmt:
	go fmt ./...

bench:
	go test -run='^$$' -bench=. -benchmem ./...

lint:
	golangci-lint run

hooks:
	git config core.hooksPath .githooks

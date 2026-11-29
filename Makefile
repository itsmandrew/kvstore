.PHONY: test fmt bench lint

test:
	go test -race ./...

fmt:
	go fmt ./...

bench:
	go test -run='^$$' -bench=. -benchmem ./...

lint:
	golangci-lint run

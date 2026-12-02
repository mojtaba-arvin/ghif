.PHONY: run test vet fmt-check check

run:
	go run ./cmd/ghif

test:
	go test -race ./...

vet:
	go vet ./...

fmt-check:
	@test -z "$$(gofmt -l .)" || (gofmt -l .; exit 1)

check: fmt-check test vet

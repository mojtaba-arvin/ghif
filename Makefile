.PHONY: run test vet fmt-check check migrate-up migrate-down

run:
	go run ./cmd/ghif

test:
	go test -p 1 -race ./...

vet:
	go vet ./...

fmt-check:
	@test -z "$$(gofmt -l .)" || (gofmt -l .; exit 1)

migrate-up:
	go run ./cmd/ghif-migrate up

migrate-down:
	go run ./cmd/ghif-migrate down

check: fmt-check test vet

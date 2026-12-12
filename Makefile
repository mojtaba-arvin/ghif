.PHONY: run test vet fmt-check check migrate-up migrate-down

run:
	go run ./cmd/ghif

test:
	go test -p 1 -race ./...

vet:
	go vet ./...

fmt-check:
	@files="$$(gofmt -l .)"; if [ -n "$$files" ]; then printf '%s\n' "$$files"; gofmt -d $$files; exit 1; fi

migrate-up:
	go run ./cmd/ghif-migrate up

migrate-down:
	go run ./cmd/ghif-migrate down

check: fmt-check test vet

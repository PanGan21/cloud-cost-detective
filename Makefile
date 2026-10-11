.PHONY: web openapi build test lint

web:
	cd web && npm ci && npm run build

# Writes to a temporary file first, so that a failed run does not empty openapi.json.
openapi:
	go run ./cmd/ccd openapi > web/openapi.json.tmp
	mv web/openapi.json.tmp web/openapi.json
	cd web && npm run gen:api

build: web
	go build -o bin/ccd ./cmd/ccd

test:
	go test -race ./...
	cd web && npm test -- --run

lint:
	@unformatted="$$(gofmt -l $$(go list -f '{{.Dir}}' ./...))"; \
	if [ -n "$$unformatted" ]; then echo "Run gofmt -w on these files:"; echo "$$unformatted"; exit 1; fi
	go vet ./...
	cd web && npm run typecheck && npm run lint

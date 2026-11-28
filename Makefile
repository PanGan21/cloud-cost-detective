.PHONY: web openapi proto proto-check build test lint

# The version of ccd --version and Settings. The tag v0.1.0 gives 0.1.0. Set another one with make build VERSION=x.y.z.
VERSION ?= $(shell v="$$(git describe --tags --always --dirty 2>/dev/null)"; echo "$${v:-dev}" | sed 's/^v//')
LDFLAGS = -X main.version=$(VERSION)

web:
	cd web && npm ci && npm run build

# Writes to a temporary file first, so that a failed run does not empty openapi.json.
openapi:
	go run ./cmd/ccd openapi > web/openapi.json.tmp
	mv web/openapi.json.tmp web/openapi.json
	cd web && npm run gen:api

BUF = go run github.com/bufbuild/buf/cmd/buf@v1.50.0

proto:
	cd proto && $(BUF) generate

# Generates the code into a temporary folder and compares it with the kept files.
proto-check:
	@tmp="$$(mktemp -d)"; trap 'rm -rf "$$tmp"' EXIT; \
	(cd proto && $(BUF) generate -o "$$tmp") || exit 1; \
	for f in connector.pb.go connector_grpc.pb.go; do \
		cmp -s "$$tmp/connector/v1/$$f" "proto/connector/v1/$$f" || { echo "The generated gRPC code is old. Run make proto."; exit 1; }; \
	done

build: web
	go build -ldflags "$(LDFLAGS)" -o bin/ccd ./cmd/ccd

test:
	go test -race ./...
	cd web && npm test -- --run

lint: proto-check
	@unformatted="$$(gofmt -l $$(go list -f '{{.Dir}}' ./...))"; \
	if [ -n "$$unformatted" ]; then echo "Run gofmt -w on these files:"; echo "$$unformatted"; exit 1; fi
	go vet ./...
	cd web && npm run typecheck && npm run lint

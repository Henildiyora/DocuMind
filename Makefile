# DocuMind enterprise RAG — build, test, run.
BINARY_SERVER := bin/server
BINARY_INGEST := bin/ingest
export CGO_ENABLED := 0
export PATH := /usr/local/go/bin:$(PATH)

.PHONY: check fmt vet test build web ingest run tidy clean

fmt:
	gofmt -w .

vet:
	go vet ./...

test:
	go test ./...

check: fmt vet test
	@test -z "$$(gofmt -l .)" || (echo 'gofmt needed' && gofmt -l . && exit 1)

tidy:
	go mod tidy

web:
	cd web && npm ci && npm run build
	rm -rf internal/web/dist && cp -a web/dist internal/web/dist

build:
	@test -d internal/web/dist || $(MAKE) web
	go build -o $(BINARY_SERVER) ./cmd/server
	go build -o $(BINARY_INGEST) ./cmd/ingest

ingest: build
	./$(BINARY_INGEST)

run: build
	./$(BINARY_SERVER)

clean:
	rm -rf bin data

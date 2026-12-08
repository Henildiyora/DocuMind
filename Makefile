# DocuMind enterprise RAG — build, test, run.
BINARY_SERVER := bin/server
BINARY_INGEST := bin/ingest
export CGO_ENABLED := 0
export PATH := /usr/local/go/bin:$(PATH)

.PHONY: check fmt vet test build web ingest run eval eval-acl probe-nvidia live-eval tidy clean

fmt:
	gofmt -w .

vet:
	go vet ./...

test:
	go test ./...

check: fmt vet test
	@test -z "$$(gofmt -l .)" || (echo 'gofmt needed' && gofmt -l . && exit 1)
	@go_n=$$(find . -name '*.go' ! -name '*_test.go' ! -path './.git/*' | xargs wc -l | tail -1 | awk '{print $$1}'); \
	 test_n=$$(find . -name '*_test.go' ! -path './.git/*' | xargs wc -l | tail -1 | awk '{print $$1}'); \
	 fe_n=$$(find web/src web/vite.config.ts -type f \( -name '*.ts' -o -name '*.tsx' -o -name '*.css' \) 2>/dev/null | xargs wc -l | tail -1 | awk '{print $$1}'); \
	 eval_n=$$(wc -l eval/*.py 2>/dev/null | tail -1 | awk '{print $$1}'); \
	 echo "LOC go=$$go_n (max 1500) tests=$$test_n (max 400) fe=$$fe_n (max 600) eval=$$eval_n (max 300)"; \
	 test $$go_n -le 1500 && test $$test_n -le 400 && test $$fe_n -le 600 && test $$eval_n -le 300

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

# Requires a running server + EVAL_TOKEN / labeled questions.
eval:
	python3 eval/permission_eval.py
	python3 eval/retrieve_eval.py
	python3 eval/faithfulness_eval.py

# Offline ACL proof (BM25 + fake-embed index). Does not claim NVIDIA metrics.
# Requires a running server pointed at a -fake-embed LanceDB (see CI acl job).
eval-acl:
	python3 eval/permission_retrieval_eval.py

# Fails unless embed+chat accept the key (Public API Endpoints scope).
probe-nvidia:
	python3 scripts/probe_nvidia.py

# One-shot after a working key: probe → ingest → eval → print results.json.
live-eval:
	bash scripts/live-eval.sh

clean:
	rm -rf bin data

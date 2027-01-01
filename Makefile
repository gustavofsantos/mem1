SEEDS ?= 40
FUZZTIME ?= 1m
GOVULNCHECK = golang.org/x/vuln/cmd/govulncheck@v1.11.0

.PHONY: help install try drive check vuln stress fuzz dist

help: ## list these commands
	@awk -F ':.*## ' '/^[a-z]+:.*## / { printf "make %-9s %s\n", $$1, $$2 }' Makefile

install: ## install m1 from this code
	go install ./cmd/m1

try: ## open the interface on throwaway data
	@dir=$$(mktemp -d) && MEM1_DIR=$$dir go run ./cmd/m1

drive: ## use the interface from a script, on throwaway data: make drive < script
	@dir=$$(mktemp -d) && go build -o $$dir/m1 ./cmd/m1 && \
		MEM1_DIR=$$dir go run ./internal/screen/drive $$dir/m1

check: vuln ## what CI checks: format, vet, tests, vulnerabilities, macOS and Windows
	@files=$$(gofmt -l .) && test -z "$$files" || { echo "run gofmt -w on: $$files"; exit 1; }
	go vet ./...
	go test ./...
	GOOS=darwin go vet ./...
	GOOS=darwin go test -exec true ./... # only compiles them
	GOOS=windows go build -o /dev/null ./cmd/m1

vuln: ## known vulnerabilities in the code that m1 calls; needs the network
	go run $(GOVULNCHECK) ./...

stress: ## random sessions in the interface (SEEDS=40)
	go test ./cmd/m1 -run Stress -seeds $(SEEDS)

fuzz: ## random input for the validity and the store (FUZZTIME=1m each)
	go test ./internal/memory -fuzz FuzzValidity -fuzztime $(FUZZTIME)
	go test ./internal/store -fuzz FuzzStore -fuzztime $(FUZZTIME)

dist: ## the archives of a release, from the current commit
	./dist.sh

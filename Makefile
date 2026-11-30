# terraform-provider-generator: make help lists the targets.

.DEFAULT_GOAL := help
.PHONY: help all golden fmt lint security test build clean

help: ## list the targets
	@awk 'BEGIN {FS = ":.*## "} /^[a-z-]+:.*## / {printf "  %-10s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

all: fmt lint security test build ## the gate before handing work off

golden: ## write testdata/*/zz_generated.go.golden again, then read its diff
	go test -run TestGenerate -update .

fmt: ## format the code
	gofmt -w .

lint: ## vet and lint (golangci-lint)
	go vet ./...
	golangci-lint run

security: ## gosec
	gosec -quiet ./...

test: ## the unit tests
	go test ./...

build: ## bin/terraform-provider-generator
	CGO_ENABLED=0 go build -trimpath -o bin/terraform-provider-generator .

clean: ## remove bin/
	rm -rf bin

APP := otel-swissknife
PKG := ./cmd/$(APP)
CHART := charts/$(APP)
IMAGE ?= ghcr.io/eenchev/$(APP)

# Tool versions. CI reads GOLANGCI_LINT_VERSION, HELM_VERSION and
# GOVULNCHECK_VERSION from here, so local runs and CI use the same ones.
GOLANGCI_LINT_VERSION := v2.16.0
HELM_VERSION := v4.3.3
GOVULNCHECK_VERSION := v1.11.0

VERSION ?= $(shell git describe --tags --match 'v*' --always --dirty 2>/dev/null | sed 's/^v//')
REVISION ?= $(shell git rev-parse HEAD 2>/dev/null)
LDFLAGS := -s -w -X main.version=$(VERSION) -X main.revision=$(REVISION)

.PHONY: build run test race vet fmt fmt-check lint vulncheck helm-test docker ci clean

build:
	CGO_ENABLED=0 go build -trimpath -ldflags="$(LDFLAGS)" -o bin/$(APP) $(PKG)

run: build
	./bin/$(APP)

test:
	go test ./...

race:
	go test -race ./...

vet:
	go vet ./...

fmt:
	gofmt -w $$(git ls-files '*.go')

fmt-check:
	@out="$$(gofmt -l $$(git ls-files '*.go'))"; \
	if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi

lint:
	go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION) run ./...

vulncheck:
	go run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION) ./...

helm-test:
	helm lint $(CHART)
	helm lint $(CHART) -f $(CHART)/ci/full-values.yaml
	helm template test $(CHART) > /dev/null
	helm template test $(CHART) -f $(CHART)/ci/full-values.yaml > /dev/null

docker:
	docker build --build-arg VERSION=$(VERSION) --build-arg REVISION=$(REVISION) -t $(IMAGE):dev .

ci: fmt-check vet lint test race helm-test

clean:
	rm -rf bin dist

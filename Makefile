APP := otel-swissknife
PKG := ./cmd/$(APP)
CHART := charts/$(APP)
IMAGE ?= ghcr.io/eenchev/$(APP)

# Tool versions. CI reads GOLANGCI_LINT_VERSION, HELM_VERSION and
# GOVULNCHECK_VERSION from here, so local runs and CI use the same ones.
GOLANGCI_LINT_VERSION := v2.16.0
HELM_VERSION := v4.3.3
GOVULNCHECK_VERSION := v1.11.0

# Quality limits. CI reads them from here (docs/CODE-QUALITY.md).
COVERAGE_MIN := 65
DOC_MAX_LINES := 800

VERSION ?= $(shell git describe --tags --match 'v*' --always --dirty 2>/dev/null | sed 's/^v//')
REVISION ?= $(shell git rev-parse HEAD 2>/dev/null)
LDFLAGS := -s -w -X main.version=$(VERSION) -X main.revision=$(REVISION)

OTELCOL_VERSION ?= $(shell awk '!/^\#/ && NF { print $$1; exit }' tools/otelcol-versions.txt)

.PHONY: build run test bench perf conformance spanmetrics-parity semconv-latest openapi surface parity dashboards api-types openapi-lint catalog otelcol-update schema cover doc-length changelog-check race vet fmt fmt-check lint lint-fix vulncheck helm-test web-lint web-test web-build docker hooks ci clean

# The binary with the UI: web-build first (needs Node).
build: web-build
	CGO_ENABLED=0 go build -trimpath -ldflags="$(LDFLAGS)" -o bin/$(APP) $(PKG)

run: build
	./bin/$(APP)

# bench runs each Go benchmark a fixed number of times: quick, for CI.
bench:
	go test -run '^$$' -bench . -benchtime 50x -benchmem ./...

# Load on a standalone process and on a cluster, PERF_TIME for each workload
# (docs/performance.md). PERF_ONLY picks workloads by a part of their name.
# PERF_SPLIT=1 gives the clients, the storage, the ingestors and the other
# processes one CPU each (Linux). PERF_BIN measures another binary.
# PERF_SIGNAL is traces (default), metrics, logs or profiles.
PERF_TIME ?= 30s
perf:
	OSK_PERF=$(PERF_TIME) OSK_PERF_ONLY="$(PERF_ONLY)" OSK_PERF_SPLIT=$(PERF_SPLIT) OSK_PERF_BIN=$(PERF_BIN) OSK_PERF_SIGNAL=$(PERF_SIGNAL) go test -count=1 -timeout 60m -v -run TestPerformance ./internal/parity

test:
	go test ./...

# The OTLP conformance suite (docs/conformance.md), also against a real
# Collector of OTELCOL_VERSION (default: the newest in
# tools/otelcol-versions.txt).
conformance:
	sh tools/get-otelcol.sh $(OTELCOL_VERSION)
	OSK_OTELCOL=$(CURDIR)/bin/otelcol-$(OTELCOL_VERSION)/otelcol go test -count=1 -run 'TestConformance' -v ./internal/e2e
	OSK_OTELCOL=$(CURDIR)/bin/otelcol-$(OTELCOL_VERSION)/otelcol go test -count=1 -run 'TestValidateRealCollector' -v ./internal/lint

# Compares the span-metrics preview with the real spanmetrics connector
# (docs/span-metrics.md). The test is a module of its own.
spanmetrics-parity:
	cd internal/spanmetrics/parity && go test -count=1 ./...

# Loads the model of the latest semantic-conventions release with the
# Weaver registry loader of the contracts (docs/contracts.md).
semconv-latest:
	sh tools/get-semconv.sh bin/semconv
	OSK_SEMCONV_MODEL=$(CURDIR)/bin/semconv/model go test -count=1 -run TestLatestSemconv -v ./internal/semconv

# Writes api/openapi.json from the API routes. A test fails when the file
# is out of date.
openapi:
	go test -count=1 -run TestOpenAPIUpToDate ./internal/api -update
	$(MAKE) api-types

# Writes the list of what a user can use in the standalone role
# (docs/parity-tests.md). A test fails when the file is out of date.
surface:
	go test -count=1 -run TestStandaloneSurface ./internal/parity -update

# The scenarios that compare the standalone role with the distributed setup.
parity:
	go test -count=1 -run TestParity ./internal/parity

# The Grafana dashboards in dashboards/ from internal/dashgen/source.json.
dashboards:
	go test -count=1 -run TestDashboardsUpToDate ./internal/dashgen -update

# Writes the UI's API types (web/src/lib/api.gen.ts) from api/openapi.json.
# CI fails when the file is out of date.
OPENAPI_TS_VERSION := 7.13.0
api-types:
	npx -y openapi-typescript@$(OPENAPI_TS_VERSION) api/openapi.json -o web/src/lib/api.gen.ts

# Writes the Collector compatibility catalog (internal/lint/catalog) from
# the release archives of CATALOG_VERSIONS. See
# docs/collector-compatibility.md.
CATALOG_DIR ?= bin/catalog
catalog:
	sh tools/catalog/fetch.sh $(CATALOG_DIR) $(CATALOG_VERSIONS)
	go run ./tools/catalog -in $(CATALOG_DIR) -out internal/lint/catalog -versions "$(CATALOG_VERSIONS)"

# Adds a new Collector release (docs/collector-compatibility.md): updates
# tools/otelcol-versions.txt and, when the window moved, the catalog and the
# field schema. The otelcol-update workflow runs it each week. NEWEST takes no
# release after that version.
otelcol-update:
	@win=$$(go run ./tools/otelcolupdate $(if $(NEWEST),-newest $(NEWEST))) || exit 1; \
	if [ -n "$$win" ]; then \
		echo "catalog window: $$win"; \
		$(MAKE) catalog CATALOG_VERSIONS="$$win" && $(MAKE) schema; \
	else \
		echo "the catalog has the newest Collector releases"; \
	fi

# Writes the Collector field schemas (internal/lint/catalog/schema) from the
# config.schema.yaml files of the OTELCOL_VERSION sources. See
# docs/collector-lint.md.
SCHEMA_DIR ?= bin/schema
schema:
	sh tools/schema/fetch.sh $(SCHEMA_DIR) $(OTELCOL_VERSION)
	go run ./tools/schema -core $(SCHEMA_DIR)/core-$(OTELCOL_VERSION) -contrib $(SCHEMA_DIR)/contrib-$(OTELCOL_VERSION) \
		-version $(OTELCOL_VERSION) -out internal/lint/catalog/schema/schema.json

# Lints api/openapi.json with the recommended rules of Redocly.
openapi-lint:
	REDOCLY_TELEMETRY=off npx -y @redocly/cli@2.97.0 lint api/openapi.json

# Total coverage of all packages, end-to-end tests included; fails below
# COVERAGE_MIN.
cover:
	go test -count=1 -coverpkg=./... -coverprofile=coverage.out ./...
	sh tools/check-coverage.sh coverage.out $(COVERAGE_MIN)

# Fails when a Markdown document has more than DOC_MAX_LINES lines.
doc-length:
	sh tools/check-doc-length.sh $(DOC_MAX_LINES)

# Checks the changelog files in changes/ and tests the script that combines
# them at a release (docs/RELEASING.md).
changelog-check:
	python3 tools/test_changelog.py
	python3 tools/changelog.py check

race:
	go test -race -shuffle=on ./...

vet:
	go vet ./...

# Formats with the formatters .golangci.yml enables (gofumpt, goimports).
fmt:
	go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION) fmt ./...

fmt-check:
	@out="$$(gofmt -l $$(git ls-files '*.go'))"; \
	if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi

# Linters, complexity limits and formatters; any finding fails, as in CI.
lint:
	go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION) run ./...

# Applies every fix golangci-lint can make on its own.
lint-fix:
	go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION) run --fix ./...

# The front end's lint, format and type checks, as CI runs them.
web-lint:
	cd web && npm ci && npm run lint && npm run format:check && npm run typecheck

# The front end's Vitest tests.
web-test:
	cd web && npm ci && npm test

# Builds the UI into web/dist, which the binary embeds. Git does not keep
# the build: run it before go build, and after changing web/src.
web-build:
	cd web && npm ci && npm run build

# Uses .githooks/pre-commit, which runs the lint on what is committed.
hooks:
	git config core.hooksPath .githooks

vulncheck:
	go run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION) ./...

DIST = --set mode=distributed --set sharedStorage.type=file --set sharedStorage.dir=/data/shared

helm-test:
	helm lint $(CHART)
	helm lint $(CHART) -f $(CHART)/ci/full-values.yaml
	helm template test $(CHART) > /dev/null
	helm template test $(CHART) -f $(CHART)/ci/full-values.yaml > /dev/null
	@# Every deployment flavor has an example (chart README, "Deployment flavors").
	set -e; for f in $$(ls examples/kubernetes/*.yaml examples/distributed/values*.yaml | grep -v sidecar); do \
		helm lint $(CHART) -f $$f; helm template test $(CHART) -f $$f > /dev/null; done
	helm template test $(CHART) -f examples/distributed/values.yaml | grep -q 'clusterIP: None'
	@# values.schema.json must refuse unknown values and wrong types.
	! helm template test $(CHART) --set replicaCount=2 > /dev/null 2>&1
	! helm template test $(CHART) --set ports.ui=0 > /dev/null 2>&1
	! helm template test $(CHART) --set-json 'extraVolumeMounts=[{"name":"x"}]' > /dev/null 2>&1
	! helm template test $(CHART) --set-json 'mountFiles=[{"name":"x","mountPath":"/x","secret":"a","configMap":"b"}]' > /dev/null 2>&1
	@# The Arrow port opens only on request.
	! helm template test $(CHART) | grep -q 'arrow-listen'
	helm template test $(CHART) --set arrow.enabled=true | grep -q 'arrow-listen=0.0.0.0:4319'
	@# The MCP sidecar needs tokens or noAuth.
	! helm template test $(CHART) --set mcp.enabled=true > /dev/null 2>&1
	helm template test $(CHART) --set mcp.enabled=true --set mcp.noAuth=true > /dev/null
	@# Without tokensSecret, the MCP config refers to no token file.
	! helm template test $(CHART) --set mcp.enabled=true --set mcp.noAuth=true | grep -q 'mcp-tokens'
	# Basic auth users need their Secret; the roles are in the MCP config.
	! helm template test $(CHART) --set mcp.enabled=true --set-json 'mcp.basicAuth.users=[{"username":"a","role":"read","passwordKey":"a"}]' > /dev/null 2>&1
	helm template test $(CHART) -f $(CHART)/ci/full-values.yaml | grep -q 'password_hash: $${file:/secrets/mcp-users/bob-hash}'
	@# mcp.allowedHosts goes to the MCP config.
	helm template test $(CHART) --set mcp.enabled=true --set mcp.noAuth=true \
		--set 'mcp.allowedHosts={mcp.example.com}' | grep -q -- '- mcp.example.com'
	! helm template test $(CHART) --set mcp.enabled=true --set mcp.noAuth=true \
		--set 'mcp.allowedHosts={https://x}' > /dev/null 2>&1
	@# mcp.oauth is client auth too, and needs a resource URL.
	helm template test $(CHART) --set mcp.enabled=true --set mcp.oauth.issuer=https://idp.example.com \
		--set mcp.oauth.resource=https://mcp.example.com/mcp | grep -q 'resource: https://mcp.example.com/mcp'
	! helm template test $(CHART) --set mcp.enabled=true --set mcp.oauth.issuer=https://idp.example.com > /dev/null 2>&1
	@# mcp.tools goes to the MCP config only when set.
	! helm template test $(CHART) --set mcp.enabled=true --set mcp.noAuth=true | grep -q 'allow:'
	helm template test $(CHART) --set mcp.enabled=true --set mcp.noAuth=true \
		--set 'mcp.tools.allow={capture,stats}' | grep -q -- '- capture'
	@# ui.tls with client certificates: TCP probes.
	helm template test $(CHART) --set config.ui.tls.cert_file=/c --set config.ui.tls.key_file=/k \
		--set config.ui.tls.client_ca_file=/ca | grep -q 'tcpSocket'
	@# The metrics port of an ingestor: its own TLS, and the scrape credentials.
	helm template test $(CHART) $(DIST) --set ingestor.config.telemetry.metrics.prometheus.tls.cert_file=/c \
		--set serviceMonitor.enabled=true | grep -c 'scheme: HTTPS' | grep -qx 3
	helm template test $(CHART) $(DIST) --set serviceMonitor.enabled=true \
		--set serviceMonitor.authorization.credentials.name=mt | grep -c 'name: mt$$' | grep -qx 3
	@# mcp.logs and mcp.metrics go to the MCP config; the metrics token is a file.
	helm template test $(CHART) -f $(CHART)/ci/full-values.yaml | grep -q 'level: debug'
	helm template test $(CHART) -f $(CHART)/ci/full-values.yaml | grep -q 'file:/secrets/mcp-metrics/token'
	@# The OpAMP port is off by default, and opamp.enabled opens it.
	! helm template test $(CHART) | grep -q 'opamp'
	helm template test $(CHART) --set opamp.enabled=true --set ports.opamp=14320 | grep -q -- '--opamp-listen=0.0.0.0:14320'
	helm template test $(CHART) --set opamp.enabled=true | grep -q 'targetPort: opamp'
	! helm template test $(CHART) | grep -q 'jaeger'
	helm template test $(CHART) --set jaeger.enabled=true | grep -q 'listen: 0.0.0.0:6831'
	helm template test $(CHART) --set jaeger.enabled=true --set ports.jaegerBinary=16832 | grep -q 'listen: 0.0.0.0:16832'
	helm template test $(CHART) --set jaeger.enabled=true | grep -q 'targetPort: jaeger-compact'
	helm template test $(CHART) --set jaeger.enabled=true --set existingConfigMap=mine | grep -q 'name: mine'
	helm template test $(CHART) --set-json 'initContainers=[{"name":"i","image":"busybox"}]' | grep -q 'initContainers:'
	@# The distributed mode: one Deployment for each role; the headless
	@# roles have no UI port, only the metrics port.
	! helm template test $(CHART) --set role=ingestor > /dev/null 2>&1
	! helm template test $(CHART) --set mode=cluster > /dev/null 2>&1
	! helm template test $(CHART) --set mode=distributed > /dev/null 2>&1
	! helm template test $(CHART) --set ingestor.replicas=2 > /dev/null 2>&1
	helm template test $(CHART) $(DIST) | grep -q -- '--role=main'
	test "$$(helm template test $(CHART) $(DIST) | grep -c '^kind: Deployment')" = 3
	test "$$(helm template test $(CHART) $(DIST) | grep -c -- '--ui-listen')" = 1
	test "$$(helm template test $(CHART) $(DIST) | grep -c -- '--grpc-listen')" = 1
	test "$$(helm template test $(CHART) $(DIST) | grep -c -- '--metrics-listen=0.0.0.0:9464')" = 2
	helm template test $(CHART) $(DIST) | grep -q 'name: test-otel-swissknife-analyzer'
	helm template test $(CHART) $(DIST) | grep -q 'app.kubernetes.io/component: ingestor'
	helm template test $(CHART) $(DIST) | grep -q 'type: file'
	helm template test $(CHART) $(DIST) --set analyzer.config.shared_storage.type=s3 | grep -q 'type: s3'
	@# Main alone has ingress, mcp and opamp; the ingestors alone have arrow and jaeger.
	test "$$(helm template test $(CHART) $(DIST) --set mcp.enabled=true --set mcp.noAuth=true | grep -c -- '--config=/etc/otel-swissknife-mcp')" = 1
	helm template test $(CHART) $(DIST) --set ingress.enabled=true | grep -A3 'service:' | grep -q 'name: test-otel-swissknife-main'
	test "$$(helm template test $(CHART) $(DIST) --set arrow.enabled=true | grep -c 'arrow-listen')" = 1
	! helm template test $(CHART) $(DIST) --set analyzer.config.x=1 --set-json 'analyzer.mcp={"enabled":true}' > /dev/null 2>&1
	! helm template test $(CHART) $(DIST) --set-json 'main.arrow={"enabled":true}' > /dev/null 2>&1
	@# Many ingestors and analyzers; Main runs one pod.
	helm template test $(CHART) $(DIST) --set ingestor.replicas=3 | grep -q 'replicas: 3'
	helm template test $(CHART) $(DIST) --set analyzer.replicas=2 | grep -q 'replicas: 2'
	# More than one Main: the leader election, the right to set the pod label,
	# the Service of the leader and the one of all replicas.
	helm template test $(CHART) $(DIST) --set main.replicas=2 | grep -A3 'leader_election:' | grep -q 'enabled: true'
	helm template test $(CHART) $(DIST) --set main.replicas=2 | grep -q 'otel-swissknife.io/leader: "true"'
	helm template test $(CHART) $(DIST) --set main.replicas=2 | grep -q 'name: test-otel-swissknife-main-replicas'
	helm template test $(CHART) $(DIST) --set main.replicas=2 | grep -q 'kind: RoleBinding'
	test "$$(helm template test $(CHART) $(DIST) --set main.replicas=2 | grep -c 'automountServiceAccountToken: true')" = 1
	helm template test $(CHART) $(DIST) --set main.replicas=2 --set serviceMonitor.enabled=true | grep -A60 'kind: ServiceMonitor' | grep -q 'otel-swissknife.io/service: replicas'
	! helm template test $(CHART) $(DIST) | grep -Eq 'leader|RoleBinding|main-replicas'
	helm template test $(CHART) $(DIST) --set main.config.cluster.leader_election.enabled=true | grep -q 'otel-swissknife.io/leader: "true"'
	! helm template test $(CHART) $(DIST) --set main.replicas=2 --set main.config.cluster.leader_election.enabled=false > /dev/null 2>&1
	! helm template test $(CHART) $(DIST) --set main.replicas=2 --set main.persistence.enabled=true > /dev/null 2>&1
	! helm template test $(CHART) --set main.replicas=2 > /dev/null 2>&1
	! helm template test $(CHART) $(DIST) --set ingestor.replicas=2 --set persistence.enabled=true > /dev/null 2>&1
	! helm template test $(CHART) $(DIST) --set analyzer.replicas=2 --set config.instance_id=a > /dev/null 2>&1
	helm template test $(CHART) $(DIST) --set main.persistence.enabled=true | grep -q 'claimName: test-otel-swissknife-main'
	helm template test $(CHART) $(DIST) --set ingestor.headlessService=true | grep -q 'name: test-otel-swissknife-ingestor-headless'
	! helm template test $(CHART) | grep -q 'clusterIP: None'
	@# Roles can be left out, and the ingestors can be a DaemonSet.
	test "$$(helm template test $(CHART) $(DIST) --set ingestor.enabled=false | grep -c '^kind: Deployment')" = 2
	! helm template test $(CHART) $(DIST) --set main.enabled=false,ingestor.enabled=false,analyzer.enabled=false > /dev/null 2>&1
	test "$$(helm template test $(CHART) $(DIST) --set ingestor.kind=DaemonSet | grep -c '^kind: DaemonSet')" = 1
	! helm template test $(CHART) $(DIST) --set ingestor.kind=DaemonSet --set ingestor.persistence.enabled=true > /dev/null 2>&1
	! helm template test $(CHART) --set ingestor.kind=DaemonSet > /dev/null 2>&1
	@# One ServiceAccount for the release, and one for each role that sets its own.
	test "$$(helm template test $(CHART) $(DIST) | grep -c '^kind: ServiceAccount')" = 1
	test "$$(helm template test $(CHART) -f examples/distributed/values-aws.yaml | grep -c '^kind: ServiceAccount')" = 3
	helm template test $(CHART) -f examples/distributed/values-aws.yaml | grep -q 'serviceAccountName: test-otel-swissknife-analyzer'
	@# The routes go to a port that is on; Main alone has them.
	! helm template test $(CHART) | grep -q 'HTTPRoute'
	! helm template test $(CHART) --set httpRoute.enabled=true > /dev/null 2>&1
	helm template test $(CHART) $(DIST) --set httpRoute.enabled=true --set 'httpRoute.parentRefs[0].name=gw' | grep -A1 'backendRefs' | grep -q 'name: test-otel-swissknife-main'
	! helm template test $(CHART) --set httpRoute.enabled=true --set 'httpRoute.parentRefs[0].name=gw' --set 'httpRoute.paths[0].path=/mcp' --set 'httpRoute.paths[0].port=mcp' > /dev/null 2>&1
	helm template test $(CHART) -f examples/kubernetes/ingress.yaml | grep -A8 'path: /mcp' | grep -q 'name: mcp'
	helm template test $(CHART) --set service.extraSpec.internalTrafficPolicy=Local | grep -q 'internalTrafficPolicy: Local'
	sh tools/check-artifacthub.sh
	sh tools/check-chart-images.sh

docker:
	docker build --build-arg VERSION=$(VERSION) --build-arg REVISION=$(REVISION) -t $(IMAGE):dev .

ci: fmt-check vet lint cover race helm-test doc-length changelog-check

clean:
	rm -rf bin dist

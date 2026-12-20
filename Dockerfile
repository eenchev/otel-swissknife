# GO_VERSION is the Go the image builds with. CI and the release workflows
# read it from here (.github/actions/setup-go), so the binary in the image and
# the one the tests ran against are built by the same Go.
ARG GO_VERSION=1.27
# NODE_VERSION builds the UI. It is the version of web/.nvmrc (a test checks).
ARG NODE_VERSION=26

# The UI (web/): built once on the build platform, the same files for every
# image platform.
FROM --platform=$BUILDPLATFORM node:${NODE_VERSION}-alpine AS web

WORKDIR /web

COPY web/package.json web/package-lock.json ./
RUN --mount=type=cache,target=/root/.npm npm ci

COPY web/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:${GO_VERSION}-alpine AS build

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

# The build context holds only what the binary is built from (.dockerignore),
# so a change to the docs, the chart or the workflows keeps this layer cached.
COPY . .
COPY --from=web /web/dist ./web/dist

# Declared after the module download: REVISION changes with every commit, and
# every RUN after an ARG depends on it.
ARG TARGETOS
ARG TARGETARCH
# VERSION is the release this image is, REVISION the commit it is built from.
# The build context has no .git, so the release workflow passes both.
ARG VERSION
ARG REVISION

RUN --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath \
    -ldflags="-s -w -X main.version=${VERSION} -X main.revision=${REVISION}" \
    -o /out/ ./cmd/otel-swissknife ./cmd/otel-swissknife-mcp

# The MCP server image (docs/mcp.md): build it with --target mcp. It is
# published as ghcr.io/eenchev/otel-swissknife-mcp.
FROM gcr.io/distroless/static-debian13:nonroot AS mcp

LABEL org.opencontainers.image.source="https://github.com/eenchev/otel-swissknife"
LABEL org.opencontainers.image.description="OTEL SwissKnife MCP server: tools for AI agents to examine and change a running otel-swissknife proxy"
LABEL org.opencontainers.image.licenses="Apache-2.0"

COPY --from=build /out/otel-swissknife-mcp /bin/otel-swissknife-mcp

USER 65532:65532

# 8090: MCP (streamable HTTP), /metrics and /healthz.
EXPOSE 8090

ENTRYPOINT ["/bin/otel-swissknife-mcp"]

# The MCP server listens on 127.0.0.1 by default. In a container it must
# listen on all interfaces. It does not start there without auth.tokens or
# auth.no_auth: give a config with --config.
CMD ["--listen=0.0.0.0:8090"]

# The proxy image, the default target. It stays the last stage, so that a
# build without --target makes it.
# A static Go binary needs no libc or shell: distroless static carries CA
# certificates (for TLS to forward destinations) and tzdata, and nothing else.
FROM gcr.io/distroless/static-debian13:nonroot AS proxy

LABEL org.opencontainers.image.source="https://github.com/eenchev/otel-swissknife"
LABEL org.opencontainers.image.description="OTEL SwissKnife: an OTLP proxy with a web UI to inspect and capture the flow"
LABEL org.opencontainers.image.licenses="Apache-2.0"

COPY --from=build /out/otel-swissknife /bin/otel-swissknife

# By number: Kubernetes checks runAsNonRoot only against a numeric user.
USER 65532:65532

# 4317 OTLP gRPC, 4318 OTLP HTTP, 8080 web UI, API and /metrics.
EXPOSE 4317 4318 8080

ENTRYPOINT ["/bin/otel-swissknife"]

# The UI binds to 127.0.0.1 by default outside a container (docs/DESIGN.md);
# inside one it has to listen on every interface to be reachable at all.
CMD ["--grpc-listen=0.0.0.0:4317", "--http-listen=0.0.0.0:4318", "--ui-listen=0.0.0.0:8080"]

# Two images: the MCP server only (the last stage, so the default) and, with
# --target web, the web program. The CI runs the tests with the Go version named here.
FROM golang:1.26.12-alpine@sha256:4d2cf55d41880773be5cf6ad35fbdd53d3555d44e476a7892594482eac973bbe AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/server ./cmd/server
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /mcp-fudo-server ./cmd/server

FROM build AS build-web
COPY cmd/web ./cmd/web
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /mcp-fudo-web ./cmd/web

# The web program, the MCP server it gives to Claude, and a browser that prints
# the PDF. Claude Code is not here: mount the one of the host, which needs glibc.
FROM debian:trixie-slim@sha256:faa19aad47c2bab02ff384beff2e98af8a452d6a089015a639b502e123d48979 AS web
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates chromium-headless-shell fonts-dejavu-core fonts-liberation \
 && rm -rf /var/lib/apt/lists/* /var/cache/apt/* /var/log/apt /var/log/dpkg.log
COPY --from=build /mcp-fudo-server /app/mcp-fudo-server
COPY --from=build-web /mcp-fudo-web /app/mcp-fudo-web
# The container has a read-only root: everything temporary goes to /tmp.
ENV HOME=/tmp LANG=C.UTF-8
USER 65532:65532
ENTRYPOINT ["/app/mcp-fudo-web", "--config", "/config.yml", "--no-browser"]
HEALTHCHECK --interval=30s --timeout=10s --start-period=10s CMD ["/app/mcp-fudo-web", "--config", "/config.yml", "--health"]

# Static base: CA certificates, no shell, runs as uid 65532.
FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5 AS server
COPY --from=build /mcp-fudo-server /mcp-fudo-server
USER 65532:65532
ENTRYPOINT ["/mcp-fudo-server"]
CMD ["--config", "/config.yml"]

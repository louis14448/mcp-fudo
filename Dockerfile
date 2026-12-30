# The MCP server only (cmd/server). The CI runs the tests with the Go version named here.
FROM golang:1.26.12-alpine@sha256:4d2cf55d41880773be5cf6ad35fbdd53d3555d44e476a7892594482eac973bbe AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/server ./cmd/server
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /mcp-fudo-server ./cmd/server

# Static base: CA certificates, no shell, runs as uid 65532.
FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
COPY --from=build /mcp-fudo-server /mcp-fudo-server
USER 65532:65532
ENTRYPOINT ["/mcp-fudo-server"]
CMD ["--config", "/config.yml"]

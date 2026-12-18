# syntax=docker/dockerfile:1
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY . .
# vendor/ is used when present (offline builds); otherwise modules are downloaded
RUN if [ ! -d vendor ]; then go mod download; fi
ARG TARGETOS TARGETARCH
# VERSION is what MCP clients see as the server version (the release, or branch+commit)
ARG VERSION=dev
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w -X sparekey-mcp/internal/mcpsrv.Version=${VERSION}" -o /sparekey-mcp ./cmd/sparekey-mcp
RUN mkdir -p /out/data

FROM gcr.io/distroless/static-debian12:nonroot
LABEL org.opencontainers.image.licenses="AGPL-3.0-only" \
      org.opencontainers.image.source="https://github.com/MenshikovDmitry/sparekey-mcp"
COPY --from=build /sparekey-mcp /sparekey-mcp
COPY --from=build --chown=65532:65532 /out/data /data
USER nonroot:nonroot
VOLUME /data
EXPOSE 8080 8081
ENTRYPOINT ["/sparekey-mcp"]

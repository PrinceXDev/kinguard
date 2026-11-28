# Agent daemon + CLI. Static binaries on distroless, non-root.
FROM golang:1.26 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/bin/kinguardd ./cmd/kinguardd \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/bin/kgctl ./cmd/kgctl \
 && mkdir -p /out/data/inbox /out/traces

FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /app
COPY --from=build /out/bin/ /app/
# Writable dirs owned by nonroot (65532) so named volumes inherit the owner.
COPY --from=build --chown=65532:65532 /out/data /app/data
COPY --from=build --chown=65532:65532 /out/traces /app/traces
COPY config /app/config
COPY traps /app/traps
ENV KG_ADDR=0.0.0.0:8080 \
    KG_DATA_DIR=/app/data \
    KG_TRACES_DIR=/app/traces \
    MAILPIT_URL=http://mailpit:8025 \
    KG_SMTP=mailpit:1025
USER nonroot:nonroot
EXPOSE 8080
ENTRYPOINT ["/app/kinguardd"]

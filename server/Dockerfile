# Build stage: the server is a single static Go binary.
FROM golang:1.22-alpine AS build
WORKDIR /src

# The whole module is copied because `go mod tidy` has to see every package it
# resolves (this repository also contains the Wails installer).
COPY . .
RUN go mod tidy
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
    go build -trimpath -ldflags "-s -w" -o /out/nebula-server ./cmd/nebula-server

# Runtime: no shell, no libc, nothing to patch.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/nebula-server /usr/local/bin/nebula-server
USER nonroot
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/nebula-server"]
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 \
  CMD ["/usr/local/bin/nebula-server", "-healthcheck", "http://127.0.0.1:8080/healthz"]

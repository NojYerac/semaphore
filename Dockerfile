# Build stage
FROM golang:1.27.5-alpine AS builder

# Install build dependencies
RUN apk add --no-cache git ca-certificates

WORKDIR /build

# Copy go mod files
COPY go.mod go.sum ./

# Download dependencies
RUN go mod download

# Copy source code
COPY . .

# Build the binary
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build \
    -o ./build/semaphore \
    -ldflags="-s -w \
        -X github.com/nojyerac/go-lib/version.semVer=$(cat VERSION 2>/dev/null || echo 0.0.0) \
        -X github.com/nojyerac/go-lib/version.gitSHA=$(git rev-parse HEAD 2>/dev/null || echo unknown) \
        -X github.com/nojyerac/go-lib/version.serviceName=semaphore" \
    ./semaphore

RUN adduser -u 1000 -D semaphore && \
    chown semaphore:semaphore ./build/semaphore

# The config loader needs its directory to exist, even with no files in it.
RUN mkdir /empty-config

# Final stage
FROM scratch

COPY --from=builder /etc/passwd /etc/passwd
# Root certificates for outbound HTTPS (JWKS, audit sink, OTLP).
COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
# Copy the binary
COPY --from=builder /build/build/semaphore /semaphore
# Empty by default; config.* files mounted here are loaded. Env vars take precedence.
COPY --from=builder /empty-config /config
ENV SEMAPHORE_CONFIG_DIR=/config
USER semaphore

# Run the binary
ENTRYPOINT ["/semaphore"]

# Build stage
FROM golang:1.24-alpine AS builder

# Install necessary packages
RUN apk add --no-cache git ca-certificates tzdata

# Create appuser for security
RUN adduser -D -g '' appuser

# Set working directory
WORKDIR /build

# Copy go mod files
COPY go.mod go.sum ./

# Download dependencies
RUN go mod download

# Copy source code
COPY . .

# Build the binary with optimizations
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build \
    -ldflags='-w -s -extldflags "-static"' \
    -a -installsuffix cgo \
    -o commitment-sidecar \
    main.go

# Final stage
FROM scratch

# Import from builder for security and certificates
COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=builder /usr/share/zoneinfo /usr/share/zoneinfo
COPY --from=builder /etc/passwd /etc/passwd

# Copy our static executable
COPY --from=builder /build/commitment-sidecar /commitment-sidecar

# Use an unprivileged user
USER appuser

# Document the port (configurable via environment)
EXPOSE 8080

# Health check will be handled by the orchestration platform
# Since we're using scratch image, no curl/wget available
# Scaleway and other platforms can use the /health endpoint directly

# Run the binary
ENTRYPOINT ["/commitment-sidecar"]

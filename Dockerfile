FROM golang:1.23-alpine AS builder

WORKDIR /app
COPY go.mod ./
COPY main.go ./

# Build the Go API wrapper
RUN go build -o beads-api main.go

# Install beads CLI
# This assumes the beads repo is public. If it's private or you want a specific version,
# you can copy a pre-built linux binary instead.
RUN go install github.com/gastownhall/beads/cmd/bd@latest

FROM alpine:latest

# Install runtime dependencies required by dolt and beads
RUN apk add --no-cache bash curl git

# Install Dolt (the underlying SQL engine beads uses)
RUN curl -L https://github.com/dolthub/dolt/releases/latest/download/install.sh | bash

WORKDIR /app

# Copy the API binary from builder
COPY --from=builder /app/beads-api .

# Copy the beads binary
COPY --from=builder /go/bin/bd /usr/local/bin/bd

# Copy and set up the startup script
COPY start.sh .
RUN chmod +x start.sh

# Environment variables
ENV PORT=8080
# Set this when deploying to Cloud Run
# ENV FEDERATION_REMOTE="gs://your-bucket-name/project-folder"

EXPOSE 8080

CMD ["./start.sh"]
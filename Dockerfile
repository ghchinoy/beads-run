# Stage 1: Build the UI
FROM node:20-alpine AS ui-builder
WORKDIR /ui
COPY ui/package*.json ./
RUN npm ci
COPY ui/ ./
RUN npm run build

# Stage 2: Build the Go API and Beads CLI
FROM golang:alpine AS go-builder
WORKDIR /app
COPY go.mod go.sum ./
COPY main.go ./

# Install C compiler for CGO (required by embedded dolt)
RUN apk add --no-cache gcc g++ musl-dev icu-dev

# Build the Go API wrapper
RUN go build -o beads-api main.go

# Install beads CLI
# This assumes the beads repo is public. If it's private or you want a specific version,
# you can copy a pre-built linux binary instead.
RUN CGO_ENABLED=1 go install github.com/steveyegge/beads/cmd/bd@latest

# Stage 3: Final runtime image
FROM alpine:latest

# Install runtime dependencies required by dolt and beads (CGO linked libraries)
RUN apk add --no-cache bash curl git icu-libs libstdc++ libgcc

# Install Dolt (the underlying SQL engine beads uses)
RUN curl -L https://github.com/dolthub/dolt/releases/latest/download/install.sh | bash

WORKDIR /app

# Copy the API binary from builder
COPY --from=go-builder /app/beads-api .

# Copy the beads binary
COPY --from=go-builder /go/bin/bd /usr/local/bin/bd

# Copy the built UI static files
COPY --from=ui-builder /ui/dist ./ui/dist

# Environment variables
ENV PORT=8080
# Set this when deploying to Cloud Run
# ENV BASE_GCS_URI="gs://your-bucket-name/base-folder"

EXPOSE 8080

CMD ["./beads-api"]

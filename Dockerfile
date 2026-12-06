# Versions are pinned so builds are reproducible. Bump deliberately.
ARG NODE_VERSION=24
ARG GO_VERSION=1.26
ARG ALPINE_VERSION=3.22
# bd release; see https://github.com/steveyegge/beads/releases
ARG BD_VERSION=v1.3.4
# Dolt CLI & sql-server; serves Dolt 1.x and 2.x remotes via shared local sql-server.
ARG DOLT_VERSION=v2.8.0

# Stage 1: Build the UI.
FROM node:${NODE_VERSION}-alpine AS ui-builder
WORKDIR /ui
COPY ui/package*.json ./
COPY ui/vendor ./vendor
RUN npm ci
COPY ui/ ./
RUN npm run build

# Stage 2: Build the API server and the bd CLI.
FROM golang:${GO_VERSION}-alpine AS go-builder
ARG BD_VERSION
ARG VERSION=dev
ARG COMMIT=none
ARG BUILD_DATE=unknown
# bd's go.mod may require a newer patch toolchain than the base image.
ENV GOTOOLCHAIN=auto
# CGO is required for bd's embedded Dolt engine. The gms_pure_go tag uses Go's
# regexp instead of ICU, so no ICU headers or runtime libraries are needed.
RUN apk upgrade --no-cache && apk add --no-cache gcc g++ musl-dev
RUN CGO_ENABLED=1 go install -tags gms_pure_go github.com/steveyegge/beads/cmd/bd@${BD_VERSION}

WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
RUN CGO_ENABLED=0 go build -trimpath \
    -ldflags "-s -w -X main.version=${VERSION} -X main.commit=${COMMIT} -X main.date=${BUILD_DATE}" \
    -o beads-api .

# Stage 3: Runtime image.
FROM alpine:${ALPINE_VERSION}
ARG DOLT_VERSION
RUN apk upgrade --no-cache && apk add --no-cache bash ca-certificates curl git libstdc++ libgcc

RUN curl -fsSL "https://github.com/dolthub/dolt/releases/download/${DOLT_VERSION}/install.sh" | bash

RUN addgroup -S beads \
 && adduser -S -G beads -h /home/beads beads \
 && mkdir -p /app /tmp/beads-workspaces \
 && chown -R beads:beads /app /tmp/beads-workspaces

WORKDIR /app
COPY --chown=beads:beads --from=go-builder /app/beads-api .
COPY --from=go-builder /go/bin/bd /usr/local/bin/bd
COPY --chown=beads:beads --from=ui-builder /ui/dist ./ui/dist

USER beads
ENV HOME=/home/beads
# Dolt needs a commit identity to author the merge commits a pull creates;
# without one even a no-op pull fails.
RUN dolt config --global --add user.name "beads-run" \
 && dolt config --global --add user.email "beads-run@localhost" \
 && git config --global user.name "beads-run" \
 && git config --global user.email "beads-run@localhost"

ENV PORT=8080
# Required at deploy time, e.g. gs://your-bucket/base-folder
# ENV BASE_GCS_URI=""

EXPOSE 8080
CMD ["./beads-api"]

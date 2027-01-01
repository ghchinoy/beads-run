# Versions are pinned so builds are reproducible. Bump deliberately.
ARG NODE_VERSION=24
ARG GO_VERSION=1.26
ARG DEBIAN_VERSION=bookworm-slim
# bd release; see https://github.com/gastownhall/beads/releases
ARG BD_VERSION=v1.5.1
# Dolt CLI & sql-server; serves Dolt 1.x and 2.x remotes via shared local sql-server.
ARG DOLT_VERSION=v2.9.1

# Stage 1: Build the UI.
FROM node:${NODE_VERSION}-alpine AS ui-builder
WORKDIR /ui
COPY ui/package*.json ./
COPY ui/vendor ./vendor
RUN npm ci
COPY ui/ ./
RUN npm run build

# Stage 2: Build the API server.
FROM golang:${GO_VERSION}-alpine AS go-builder
ARG VERSION=dev
ARG COMMIT=none
ARG BUILD_DATE=unknown
ARG BD_VERSION
ARG DOLT_VERSION
# go.mod may require a newer patch toolchain than the base image.
ENV GOTOOLCHAIN=auto

WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
RUN CGO_ENABLED=0 go build -trimpath \
    -ldflags "-s -w -X main.version=${VERSION} -X main.commit=${COMMIT} -X main.date=${BUILD_DATE} -X main.bdVersion=${BD_VERSION} -X main.doltVersion=${DOLT_VERSION}" \
    -o beads-api .

# Stage 3: Runtime image (Debian glibc runs official prebuilt bd linux/amd64 & arm64 binaries).
FROM debian:${DEBIAN_VERSION}
ARG TARGETARCH
ARG VERSION=dev
ARG COMMIT=none
ARG BUILD_DATE=unknown
ARG BD_VERSION
ARG DOLT_VERSION

LABEL org.opencontainers.image.title="beads-run" \
      org.opencontainers.image.description="Stateless Cloud Run service and Beads Explorer UI (bd ${BD_VERSION}, Dolt ${DOLT_VERSION})" \
      org.opencontainers.image.source="https://github.com/ghchinoy/beads-run" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${COMMIT}" \
      org.opencontainers.image.created="${BUILD_DATE}" \
      io.beads-run.bd-version="${BD_VERSION}" \
      io.beads-run.dolt-version="${DOLT_VERSION}"

RUN export DEBIAN_FRONTEND=noninteractive \
 && apt-get update \
 && apt-get upgrade -y \
 && apt-get install -y --no-install-recommends ca-certificates curl git \
 && rm -rf /var/lib/apt/lists/*

RUN set -eu \
 && ARCH="${TARGETARCH:-$(dpkg --print-architecture)}" \
 && BD_VER="${BD_VERSION#v}" \
 && TARBALL="beads_${BD_VER}_linux_${ARCH}.tar.gz" \
 && BASE_URL="https://github.com/gastownhall/beads/releases/download/${BD_VERSION}" \
 && TMPDIR="$(mktemp -d)" \
 && curl -fsSL "${BASE_URL}/${TARBALL}" -o "${TMPDIR}/${TARBALL}" \
 && curl -fsSL "${BASE_URL}/checksums.txt" -o "${TMPDIR}/checksums.txt" \
 && awk -v f="${TARBALL}" '$2 == f { print; found=1 } END { exit !found }' \
      "${TMPDIR}/checksums.txt" > "${TMPDIR}/expected.sha256" \
 && (cd "${TMPDIR}" && sha256sum -c expected.sha256) \
 && tar -xzf "${TMPDIR}/${TARBALL}" -C "${TMPDIR}" bd \
 && install -m 0755 "${TMPDIR}/bd" /usr/local/bin/bd \
 && rm -rf "${TMPDIR}"

RUN curl -fsSL "https://github.com/dolthub/dolt/releases/download/${DOLT_VERSION}/install.sh" | bash

RUN groupadd --system beads \
 && useradd --system --gid beads --create-home --home-dir /home/beads beads \
 && mkdir -p /app /tmp/beads-workspaces \
 && chown -R beads:beads /app /tmp/beads-workspaces

WORKDIR /app
COPY --chown=beads:beads --from=go-builder /app/beads-api .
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

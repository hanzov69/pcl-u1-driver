# syntax=docker/dockerfile:1
#
# Prusa Connect with the Snapmaker U1 driver compiled in.
#
# A driver is compiled in: cmd/compose-build generates a one-off main package
# that blank-imports the core and the modules build.yaml names, and builds one
# binary. This puts that binary onto the official image, so the user, the
# read-only rootfs and the healthcheck are the official ones.
#
# Build it with `make image`. The context is this repository with the
# prusa-connect checkout at .upstream/prusa-connect (`make upstream`), and
# `pcl-app-builder` is upstream's own web-app stage, which `make image` builds
# first.
#
# The binary is cross-compiled, and the last stage only copies it onto the
# official image of the target platform, so linux/amd64 and linux/arm64 both
# build on either machine with no emulation.

ARG PCL_VERSION=0.1.0-beta.2
ARG GO_VERSION=1.26.11

# Built for the build machine: it only produces static files.
FROM --platform=$BUILDPLATFORM pcl-app-builder AS app

FROM --platform=$BUILDPLATFORM golang:${GO_VERSION}-trixie AS builder
ARG PCL_VERSION
ARG TARGETOS TARGETARCH
COPY . /src
WORKDIR /src/.upstream/prusa-connect
RUN go mod download
# The web app, where the `full` variant embeds it from, compressed as upstream does.
COPY --from=app /app/frontend/dist ./internal/transport/http/httpapi/appdist
RUN go run ./cmd/compress-app ./internal/transport/http/httpapi/appdist
# compose-build runs on the build machine. The go build it runs cross-compiles.
RUN go build -o /usr/local/bin/compose-build ./cmd/compose-build
# compose-build also `go run`s a helper of the core's (detect-build-tags), and
# passes it the same GOOS and GOARCH as the build. Cross-compiling, that helper
# would be built for the target and could not run here ("exec format error").
# This stands in front of go on PATH and gives `go run` the build machine's
# own platform; every other go command keeps the target.
RUN printf '%s\n' '#!/bin/sh' 'if [ "$1" = run ]; then unset GOOS GOARCH; fi' 'exec /usr/local/go/bin/go "$@"' > /go/bin/go \
 && chmod +x /go/bin/go && [ "$(command -v go)" = /go/bin/go ]
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    GOFLAGS="-ldflags=-X=github.com/prusa3d/prusa-connect/internal/kernel/version.stamped=${PCL_VERSION}+u1" \
    compose-build --config /src/build.yaml --output /prusa_connect \
 && go version -m /prusa_connect | grep -E 'pcl-u1-driver|prusa-connect'

FROM ghcr.io/prusa3d/prusa-connect:${PCL_VERSION}
ARG PCL_VERSION
ARG DRIVER_VERSION=dev
ARG IMAGE_SOURCE=https://github.com/hanzov69/pcl-u1-driver
LABEL org.opencontainers.image.title="Prusa Connect with the Snapmaker U1 driver" \
      org.opencontainers.image.description="Prusa Connect ${PCL_VERSION} by Prusa Research, with the community Snapmaker U1 driver ${DRIVER_VERSION} compiled in. Not an official Prusa image." \
      org.opencontainers.image.source="${IMAGE_SOURCE}" \
      org.opencontainers.image.version="${PCL_VERSION}-u1-${DRIVER_VERSION}" \
      com.github.hanzov69.pcl-u1-driver.version="${DRIVER_VERSION}"
COPY --from=builder /prusa_connect /prusa_connect

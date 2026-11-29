#!/usr/bin/env bash
# Build a Go command into a container image with ko and load it into the local
# Docker daemon under the given reference.
#
#   hack/ko-build.sh ./services/web/cmd/server momentum/web:dev
#
# Tilt calls this from custom_build with $EXPECTED_REF. OrbStack's Kubernetes
# shares the Docker image store, so the loaded image is usable by pods directly
# (no registry, no push); the tag must not be :latest (see deploy/README.md).
set -euo pipefail

if [[ $# -ne 2 ]]; then
  echo "usage: $0 <go-package> <image-ref>" >&2
  exit 2
fi
pkg=$1
ref=$2

# To bump the base image: run `crane digest cgr.dev/chainguard/static:latest`
# (or `docker buildx imagetools inspect cgr.dev/chainguard/static:latest`), put
# the printed multi-arch index digest after `@sha256:` below, then rebuild.
# Pinned base image (distroless, runs as uid 65532). Multi-arch index digest.
export KO_DEFAULTBASEIMAGE="${KO_DEFAULTBASEIMAGE:-cgr.dev/chainguard/static:latest@sha256:8658e9eaeb2294fa0e49b0667f7d66b4e21fa7690b8d2a4c30cd1d013ceb9eb7}"
# ko.local = load into the local Docker daemon instead of pushing.
export KO_DOCKER_REPO=ko.local

# Build only for the node's architecture. On OrbStack the node is the host's arch.
arch="${KO_ARCH:-$(go env GOARCH)}"

built=$(ko build --platform="linux/${arch}" --sbom=none \
  --image-label=org.opencontainers.image.source=https://github.com/SpencerPergande/momentum \
  "$pkg")
docker tag "$built" "$ref"
echo "$ref"

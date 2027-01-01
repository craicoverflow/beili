#!/usr/bin/env bash
# Builds the linux/amd64 image (the homelab is x86_64) and pushes it to the
# homelab registry.
#
# Usage: scripts/docker-push.sh [TAG]     (default: git describe)
#
# A plain semver tag (1.2.3 or v1.2.3) also moves the floating :<major> tag
# (:v1 for v1.2.5), which production follows, and :latest. Anything with a
# suffix (-rc.1, -4-gabc1234, -dirty) or a bare commit hash is pushed under its
# own tag only.
#
# REGISTRY defaults to localhost:5000 on the homelab server itself and to its
# LAN address elsewhere (plain HTTP, so it must be in the daemon's
# insecure-registries). Over Tailscale instead:
#   REGISTRY=registry.phelanenda.com scripts/docker-push.sh   (after docker login)
#
# Works with the bash 3.2 that macOS ships.
set -euo pipefail
cd "$(dirname "$0")/.."

if [ -z "${REGISTRY:-}" ]; then
  # Ask for the repository, not just any answer: macOS uses port 5000 itself.
  if curl -sf -m 3 http://localhost:5000/v2/beili/tags/list >/dev/null 2>&1; then
    REGISTRY=localhost:5000
  else
    REGISTRY=192.168.50.67:5000
  fi
fi
image="${IMAGE:-$REGISTRY/beili}"
tag="${1:-$(git describe --tags --always --dirty)}"

tags=(-t "$image:$tag")
if [[ "$tag" =~ ^v?[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  tags+=(-t "$image:${tag%%.*}" -t "$image:latest")
fi

echo "docker-push: building $image:$tag" >&2
docker buildx build --platform "${PLATFORM:-linux/amd64}" \
  --build-arg VERSION="$tag" "${tags[@]}" --push .

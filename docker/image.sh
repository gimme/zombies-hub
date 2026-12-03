#!/usr/bin/env bash
# docker/image.sh - build the server image (docker/Dockerfile, target release).
#
#   docker/image.sh [name:tag]      default zombies-hub:latest
#
# The image has the server, Wine and the page. It runs anywhere Docker runs (Unraid, Compose, docker run) and needs
# only the game files, mounted at /game. It has no engine in it: the server downloads its engine build the first time
# it starts (internal/bo1zombies). Nor has it the launcher, whose releases are on GitHub. The image's
# org.opencontainers.image.revision label is the commit it was built from (git describe).
set -euo pipefail
. "$(dirname "$0")/host.sh"
here=$(abs "$(dirname "$0")")
root=$(abs "$here/..")
tag=${1:-zombies-hub:latest}

revision=$(git -C "$root" describe --always --dirty 2>/dev/null || echo unknown)
# The image is an x86-64 one whatever machine builds it: the games are x86 programs, and Ubuntu has the 32-bit Wine
# that runs them for x86 alone. A Mac with Apple's processor would build one for its own otherwise, and fail where
# the build installs Wine (no i386 packages on ports.ubuntu.com). It builds this one under Docker Desktop's emulation,
# with Rosetta on there (docs/hosting.md): the Dockerfile's Wine stages alone, the rest on the Mac's own processor.
docker build --platform linux/amd64 -f "$here/Dockerfile" --target release -t "$tag" \
    --label org.opencontainers.image.revision="$revision" \
    --build-context repo="$root" --build-context webpage="$root/web" "$here"
echo "built $tag ($revision)"

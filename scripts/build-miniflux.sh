#!/usr/bin/env bash
# Gets Miniflux at the commit that this project follows, and builds testdata/miniflux in it.
# usage: build-miniflux.sh <folder for the source> <program to write>
set -euo pipefail

readonly VERSION=2.3.7
readonly COMMIT=61f750bf457f20be6b70cf63183a68f6ebbf97b7
readonly SOURCE=$1
readonly PROGRAM=$2
readonly COMMAND="${SOURCE}/internal/miniflux-blood"

git init --quiet "${SOURCE}"
git -C "${SOURCE}" fetch --quiet --depth 1 https://github.com/miniflux/v2 "${COMMIT}"
git -C "${SOURCE}" checkout --quiet "${COMMIT}"
mkdir -p "${COMMAND}" "$(dirname "${PROGRAM}")"
cp testdata/miniflux/main.go "${COMMAND}/main.go"
go build -C "${SOURCE}" -ldflags "-X miniflux.app/v2/internal/version.Version=${VERSION}" -o "$(cd "$(dirname "${PROGRAM}")" && pwd)/$(basename "${PROGRAM}")" ./internal/miniflux-blood

#!/usr/bin/env bash
# Runs the tests that Miniflux has for its API against our server. Each test keeps what it expects.
# TEST_DATABASE_URL names an empty PostgreSQL database for them.
# usage: test-api.sh <folder where build-miniflux.sh put the source> <our program>
set -euo pipefail

readonly SOURCE=$1
readonly PATCH=testdata/miniflux/server-tests.patch
# The tests of what the server has so far. Others can pass as well, only because a missing page is a page not found.
readonly TESTS='^(TestHealthcheckEndpoint|TestVersionEndpoint|TestInvalidCredentials|TestGetMeEndpoint)$'
TEST_PROGRAM="$(cd "$(dirname "$2")" && pwd)/$(basename "$2")"
export TEST_PROGRAM

: "${TEST_DATABASE_URL:?names the database for the tests}"
git -C "${SOURCE}" checkout --quiet -- internal/http/server/servertest
git -C "${SOURCE}" apply "${PWD}/${PATCH}"
go test -C "${SOURCE}" -count=1 -v -run "${TESTS}" ./internal/api

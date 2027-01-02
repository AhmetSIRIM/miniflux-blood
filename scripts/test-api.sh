#!/usr/bin/env bash
# Runs the tests that Miniflux has for its API against our server. Each test keeps what it expects.
# TEST_DATABASE_URL names an empty PostgreSQL database for them.
# usage: test-api.sh <folder where build-miniflux.sh put the source> <our program>
set -euo pipefail

readonly SOURCE=$1
readonly PATCH=testdata/miniflux/server-tests.patch
# The tests of what the server has so far. Others can pass as well, only because a missing page is a page not found.
# TestMarkUserAsReadEndpoint, TestMarkCategoryAsReadEndpoint and TestMarkFeedAsReadEndpoint also ask for entries,
# TestFeedCreationWithoutCategoryReturnsBadRequest imports a file, and TestGetFeedIcon and TestGetIconByIconIDFromAnotherUser
# expect the icon of a new feed. The feeds come from a server that the tests start on this computer.
TESTS="TestHealthcheckEndpoint|TestVersionEndpoint|TestInvalidCredentials|TestAPIKeysEndpoint|TestFetchIntegrationsStatusEndpoint"
TESTS+="|TestGetMeEndpoint|TestGetUser.*|TestCreateUser.*|TestCannotCreateDuplicateUser|TestRemoveUser.*|TestUpdateUser.*"
TESTS+="|TestRegularUsersCannotUpdateOtherUsers|TestCannotMarkUserAsReadAsOtherUser"
TESTS+="|TestCreateCategory.*|TestCannotCreateDuplicatedCategory|TestUpdateCategory.*|TestUpdateNonexistentCategory"
TESTS+="|TestDeleteCategoryEndpoint|TestCannotDeleteNonexistentCategory|TestCannotDeleteCategoryOfAnotherUser"
TESTS+="|TestGetCategoriesEndpoint"
TESTS+="|TestCreateFeed.*|TestCannotCreateDuplicatedFeed|TestCreateDisabledFeed|TestUpdateFeed.*"
TESTS+="|TestCannotHaveDuplicateFeedWhenUpdatingFeed|TestFeedRuleValidation|TestFetchCountersEndpoint|TestDeleteFeedEndpoint"
TESTS+="|TestRefreshFeedEndpoint|TestGetFeedEndpoint|TestGetFeedsEndpoint|TestGetCategoryFeedsEndpoint"
TESTS+="|TestGetFeedIconWithNonexistentFeedID|TestGetIconWithNonexistentIconID"
readonly TESTS
TEST_PROGRAM="$(cd "$(dirname "$2")" && pwd)/$(basename "$2")"
export TEST_PROGRAM
export FETCHER_ALLOW_PRIVATE_NETWORKS=1

: "${TEST_DATABASE_URL:?names the database for the tests}"
git -C "${SOURCE}" checkout --quiet -- internal/http/server/servertest
git -C "${SOURCE}" apply "${PWD}/${PATCH}"
go test -C "${SOURCE}" -count=1 -v -run "^(${TESTS})$" ./internal/api

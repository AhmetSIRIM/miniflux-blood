package main

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// messages are what a feed can say about its last failure, by their names in the translations of Miniflux.
var messages = []string{
	"error.database_error", "error.duplicated_feed", "error.feed_format_not_detected", "error.http_bad_gateway", "error.http_body_read",
	"error.http_cloudflare_challenge", "error.http_empty_response", "error.http_empty_response_body", "error.http_forbidden",
	"error.http_gateway_timeout", "error.http_internal_server_error", "error.http_not_authorized", "error.http_resource_not_found",
	"error.http_response_too_large", "error.http_service_unavailable", "error.http_too_many_requests", "error.http_unexpected_status_code",
	"error.network_operation", "error.network_timeout", "error.tls_error", "error.unable_to_parse_feed",
}

// messageTable takes the messages out of the translations in a folder. Each has one value at most.
func messageTable(folder string) string {
	files, err := filepath.Glob(filepath.Join(folder, "*.json"))
	if err != nil || len(files) == 0 {
		log.Fatalf("no translations in %s: %v", folder, err)
	}
	slices.Sort(files)
	var rows strings.Builder
	for _, file := range files {
		content, err := os.ReadFile(file)
		if err != nil {
			log.Fatal(err)
		}
		translations := map[string]any{}
		if err := json.Unmarshal(content, &translations); err != nil {
			log.Fatal(err)
		}
		language := strings.TrimSuffix(filepath.Base(file), ".json")
		fmt.Fprintf(&rows, "    // %s\n", language)
		for _, name := range messages {
			text, ok := translations[name].(string)
			if !ok || strings.Count(text, "%") > 1 {
				log.Fatalf("%s: %s is %v", file, name, translations[name])
			}
			fmt.Fprintf(&rows, "    (%q, %q, \"%s\"),\n", language, name, strings.NewReplacer(`\`, `\\`, `"`, `\"`, "$", "$$").Replace(text))
		}
	}
	return fmt.Sprintf(`// SPDX-FileCopyrightText: Copyright The Miniflux Authors. All rights reserved.
// SPDX-License-Identifier: Apache-2.0
// Changed: written by cmd/tables from a part of the translations of Miniflux.
namespace miniflux_blood.locale

/// The language, the name of the message, and its text with at most one place for a value.
priv const MESSAGES: [(str, str, str); %d] = [
%s]
`, len(files)*len(messages), rows.String())
}

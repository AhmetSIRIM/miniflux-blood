package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// The reader has most of the feeds, the neighbour has some of the same, and the traveller is in a zone that only the database
// knows. The historian has feeds from times that JSON has no form for, the newcomer has none, and the twin has titles that only
// differ in their case, and some that are the same. For those the database has no order.
const readerKey, neighbourKey, travellerKey, newcomerKey, historianKey, twinKey = "X-Auth-Token: key of the reader", "X-Auth-Token: key of the neighbour", "X-Auth-Token: key of the traveller", "X-Auth-Token: key of the newcomer", "X-Auth-Token: key of the historian", "X-Auth-Token: key of the twin"

// preparedFeeds have their own numbers, so that requests can name them.
var preparedFeeds = []string{
	`INSERT INTO users (id, username, password, timezone) VALUES (1101, 'reader', '', 'Europe/Berlin'), (1102, 'neighbour', '', 'America/St_Johns'), (1103, 'traveller', '', '<+03>-03'), (1104, 'newcomer', '', 'UTC'), (1105, 'historian', '', 'Asia/Kathmandu'), (1106, 'twin', '', 'UTC')`,
	`INSERT INTO api_keys (user_id, token_hash, description) VALUES (1101, sha256('key of the reader'), ''), (1102, sha256('key of the neighbour'), ''), (1103, sha256('key of the traveller'), ''), (1104, sha256('key of the newcomer'), ''), (1105, sha256('key of the historian'), ''), (1106, sha256('key of the twin'), '')`,
	`INSERT INTO categories (id, user_id, title, hide_globally) VALUES (7001, 1101, 'News', false), (7002, 1101, '<b>&', true), (7003, 1101, 'empty', false), (7004, 1101, 'many', false), (7011, 1102, 'News', false), (7021, 1103, 'All', false), (7031, 1104, 'All', false), (7041, 1105, 'All', false), (7051, 1106, 'All', false), (7052, 1106, 'ties', false)`,
	`INSERT INTO feeds (id, user_id, category_id, title, feed_url, site_url, checked_at, next_check_at, parsing_error_count, parsing_error_msg, disabled)
		SELECT 8000 + number, user_id, category_id, title, 'https://example.org/' || number, 'https://example.org/', checked_at::timestamptz, '2025-07-02 03:04:05.000001+00', errors, CASE WHEN errors > 0 THEN 'it failed' ELSE '' END, disabled
		FROM (VALUES
			(1, 1101, 7001, 'Full', '2025-01-02 03:04:05.678+00', 0, false),
			(2, 1101, 7001, 'no errors', '2025-07-02 03:04:05+00', 0, false),
			(3, 1101, 7001, 'some errors', '2025-07-02 03:04:05.5+00', 3, false),
			(4, 1101, 7001, 'more errors', '2025-07-02', 20, false),
			(5, 1101, 7001, 'disabled', '2025-07-02', 99, true),
			(6, 1101, 7001, 'another', '2025-07-02', 0, false),
			(7, 1101, 7001, 'one more', '2025-07-02', 0, false),
			(8, 1101, 7001, 'without entries', '2025-07-02', 0, false),
			(9, 1101, 7002, 'the first time the clock shows it', '2024-10-27 00:30:00+00', 0, false),
			(10, 1101, 7002, 'the second time', '2024-10-27 01:30:00+00', 1, false),
			(11, 1101, 7002, 'after the hour that is left out', '2024-03-31 01:00:00+00', 0, false),
			(12, 1101, 7002, 'before zones', '1850-01-01 00:00:00+00', 0, false),
			(13, 1101, 7002, 'the year one', '0001-01-01 12:00:00+00', 0, false),
			(14, 1101, 7002, 'the last year', '9999-12-31 12:00:00+00', 0, false),
			(21, 1102, 7011, 'Full', '2025-01-02 03:04:05.678+00', 0, false),
			(22, 1102, 7011, 'theirs', '2025-07-02', 2, false),
			-- Only a change of the tables by hand can put a feed into the category of somebody else.
			(23, 1102, 7001, 'in the category of the reader', '2025-07-02', 0, false),
			(31, 1103, 7021, 'far away', '2025-07-02 03:04:05+00', 0, false),
			(41, 1105, 7041, 'before the year one', '0044-03-15 12:00:00+00 BC', 1, false),
			(42, 1105, 7041, 'nearly after the last year', '9999-12-31 18:14:59.999999+00', 1, false),
			(43, 1105, 7041, 'after the last year', '9999-12-31 18:15:00+00', 1, false),
			(44, 1105, 7041, 'long after', '294276-12-31 12:00:00+00', 1, false)
		) v (number, user_id, category_id, title, checked_at, errors, disabled)`,
	`UPDATE feeds SET description = 'about <b>&', language = 'en', etag_header = 'W/"x"', last_modified_header = 'yesterday', scraper_rules = 'article > p', rewrite_rules = 'nl2br', blocklist_rules = '(?i)ads', keeplist_rules = 'news',
		block_filter_entry_rules = 'EntryTitle=ads', keep_filter_entry_rules = 'EntryTitle=news', url_rewrite_rules = 'rewrite("a"|"b")', user_agent = 'agent', cookie = 'secret cookie', username = 'secret user', password = 'secret password',
		no_media_player = true, ignore_http_cache = true, allow_self_signed_certificates = true, fetch_via_proxy = true, hide_globally = true, disable_http2 = true, pushover_enabled = true, ntfy_enabled = true, crawler = true, ignore_entry_updates = true,
		apprise_service_urls = 'json://secret', webhook_url = 'https://secret.example/hook', ntfy_priority = 5, ntfy_topic = 'topic', gotify_enabled = true, gotify_token = 'secret token', pushover_priority = -2, proxy_url = 'socks5://user:secret@proxy.example:1080'
		WHERE id IN (8001, 8021)`,
	// The order of the titles depends on the collation of the database.
	`INSERT INTO feeds (id, user_id, category_id, title, feed_url, site_url, checked_at, next_check_at) SELECT 8100 + number, 1101, 7004, title, 'https://example.org/many/' || number, 'https://example.org/', '2025-01-02', '2025-01-02'
		FROM unnest(ARRAY['a', 'B', 'c', 'Á', 'ä', 'z', 'Y', '_x', '-x', '10', '9', ' space', 'i', 'ı', 'ß', 'ss', 'É', 'e', '<b>&', '日本', '👋', '"', E'line\nbreak']) WITH ORDINALITY t (title, number)`,
	`INSERT INTO feeds (id, user_id, category_id, title, feed_url, site_url, checked_at, next_check_at) SELECT 8200 + number, 1106, 7051, title, 'https://example.org/' || number, 'https://example.org/', '2025-01-02', '2025-01-02'
		FROM unnest(ARRAY['b', 'B', 'a', 'A', 'é', 'É', 'i', 'I', 'İ', 'Zz', 'zZ', 'zz']) WITH ORDINALITY t (title, number)`,
	`INSERT INTO feeds (id, user_id, category_id, title, feed_url, site_url, checked_at, next_check_at, parsing_error_count, disabled) SELECT 8300 + n, 1106, 7052, (ARRAY['Comments', 'News', 'a', 'NEWS'])[1 + n % 4], 'https://example.org/ties/' || n, 'https://example.org/', '2025-01-02', '2025-01-02', n / 4 % 2, n / 8 % 3 = 0
		FROM generate_series(1, 96) n`,
	`INSERT INTO entries (user_id, feed_id, hash, published_at, title, url, status, changed_at, created_at)
		SELECT 1106, 8300 + n, entry, '2025-01-02', '', '', 'unread', '2025-01-02', '2025-01-02' FROM generate_series(1, 48) n, generate_series(1, n / 24 + 1) entry`,
	`INSERT INTO entries (user_id, feed_id, hash, published_at, title, url, status, changed_at, created_at)
		SELECT user_id, feeds.id, name, at, name, 'https://example.org/' || name, status::entry_status, '2025-01-02', '2025-01-02'
		FROM feeds, (VALUES ('old', '2025-01-02', 'unread'), ('known', '2025-01-02', 'read'), ('last hour', now() - interval '1 hour', 'unread'), ('next hour', now() + interval '1 hour', 'unread'), ('far', '2099-01-01', 'unread')) e (name, at, status)
		WHERE feeds.id BETWEEN 8001 AND 8100 AND feeds.id NOT IN (8008, 8022) AND (name = 'old' OR feeds.id <> 8002)`,
	`INSERT INTO icons (id, hash, mime_type, content, external_id) VALUES (9001, 'shared', 'image/png', '\x89504e47', 'shared id'), (9002, 'empty', 'image/x-icon', '', ''), (9003, 'text', 'image/svg+xml;charset="<b>&"', '<svg/>', 'svg id'),
		(9004, 'unused', 'image/gif', 'gif', 'unused id'), (9005, 'theirs', 'image/gif', '\x00ff10', 'their id'), (9006, 'null', '', '\xff', NULL)`,
	// Three bytes become four characters, so each length has its own end.
	`INSERT INTO icons (id, hash, mime_type, content, external_id) SELECT 9100 + size, 'size ' || size, 'image/png', substring(decode('00fb10ff7e80', 'hex') FOR size), 'size ' || size FROM generate_series(1, 6) size`,
	`INSERT INTO icons (id, hash, mime_type, content, external_id) SELECT 9200, 'large', 'image/png', decode(string_agg(md5(n::text), ''), 'hex'), 'large id' FROM generate_series(1, 65536) n`,
	// Its JSON has more than 16 MiB, where Blood stops if nothing else is said.
	`INSERT INTO icons (id, hash, mime_type, content, external_id) SELECT 9300, 'largest', 'image/png', decode(string_agg(repeat(md5(n::text), 16), ''), 'hex'), 'largest id' FROM generate_series(1, 53248) n`,
	`INSERT INTO feed_icons (feed_id, icon_id) VALUES (8031, 9300), (8001, 9001), (8021, 9001), (8002, 9002), (8003, 9003), (8022, 9005), (8006, 9006), (8023, 9200), (8101, 9101), (8102, 9102), (8103, 9103), (8104, 9104), (8105, 9105), (8106, 9106), (8107, 9200)`,
}

// withoutTies puts feeds that follow each other and have nothing that decides about their order into one that is always the
// same. More decides about the feeds of a category than about all feeds of a user.
func (s *side) withoutTies(body string, isCategory bool) (string, error) {
	var feeds []json.RawMessage
	if json.Unmarshal([]byte(body), &feeds) != nil {
		return body, nil
	}
	type rank struct {
		Title    string
		Errors   int `json:"parsing_error_count"`
		Disabled bool
		unread   int
	}
	rankOf := func(feed json.RawMessage) (rank, error) {
		var found struct {
			rank
			ID int64
		}
		if err := json.Unmarshal(feed, &found); err != nil {
			return rank{}, err
		}
		if !isCategory {
			return rank{Title: strings.ToLower(found.Title), Errors: found.Errors}, nil
		}
		// The feeds in an answer do not say how many unread entries they have.
		err := s.store.QueryRow("SELECT count(*) FROM entries WHERE feed_id = $1 AND status = 'unread'", found.ID).Scan(&found.unread)
		return found.rank, err
	}
	ranks := make([]rank, len(feeds))
	for at, feed := range feeds {
		var err error
		if ranks[at], err = rankOf(feed); err != nil {
			return "", err
		}
	}
	for from := 0; from < len(feeds); {
		to := from + 1
		for to < len(feeds) && ranks[to] == ranks[from] {
			to++
		}
		slices.SortFunc(feeds[from:to], func(a, b json.RawMessage) int { return bytes.Compare(a, b) })
		from = to
	}
	return fmt.Sprintf("%s", feeds), nil
}

func inJSON(text string) string {
	out, err := json.Marshal(text)
	if err != nil {
		panic(err)
	}
	return string(out)
}

// changesOfFeeds returns requests that depend on what the ones before them did.
func changesOfFeeds() []exchange {
	var out []exchange
	add := func(name, request string) { out = append(out, exchange{name: name, request: request}) }
	odd := func(name, request, why string) {
		out = append(out, exchange{name: name, request: request, differs: why})
	}
	admin := "X-Auth-Token: " + apiKey
	// For the others, a feed of the reader has to look like none, also for an administrator.
	each := func(name string, request func(key string) string, why string) {
		for _, sender := range [][2]string{{"administrator", admin}, {"the neighbour", neighbourKey}, {"the reader", readerKey}} {
			odd(name+" as "+sender[0], request(sender[1]), why)
		}
	}
	change := func(id, body, key string) string { return send("PUT", "/v1/feeds/"+id, body, key) }
	lists := func(when string) {
		for _, sender := range [][2]string{{"the reader", readerKey}, {"the neighbour", neighbourKey}, {"the traveller", travellerKey}, {"the newcomer", newcomerKey}} {
			add(fmt.Sprintf("feeds of %s %s", sender[0], when), get("/v1/feeds", sender[1]))
			add(fmt.Sprintf("counters of %s %s", sender[0], when), get("/v1/feeds/counters", sender[1]))
			for _, id := range []string{"7001", "7002", "7003", "7004", "7011", "7021", "7031"} {
				add(fmt.Sprintf("feeds of %s in %s %s", sender[0], id, when), get("/v1/categories/"+id+"/feeds", sender[1]))
			}
		}
	}

	for _, path := range []string{
		"/v1/feeds/", "/v1/feeds/counters", "/v1/feeds/counters/", "/v1/feeds/8001", "/v1/feeds/8001/", "/v1/feeds/8001/icon", "/v1/feeds/8001/icon/", "/v1/feeds/8001/mark-all-as-read", "/v1/feeds/8001/mark-all-as-read/",
		"/v1/feeds/8001/other", "/v1/feeds//icon", "/v1/icons", "/v1/icons/", "/v1/icons/9001", "/v1/icons/9001/", "/v1/categories/7001/feeds", "/v1/categories/7001/feeds/", "/v1/categories//feeds", "/v1/feeds/%63ounters", "/v1/feeds/Counters",
	} {
		for _, method := range []string{"GET", "HEAD", "POST", "PATCH", "OPTIONS", "TRACE"} {
			why := ""
			if method == "HEAD" && (strings.Contains(path, "//") || path == "/v1/categories/7001/feeds") {
				why = redirected
			}
			odd(method+" "+path, bare(method, path, readerKey), why)
		}
	}
	add("OPTIONS /v1/feeds", bare("OPTIONS", "/v1/feeds", readerKey))
	odd("HEAD /v1/feeds", bare("HEAD", "/v1/feeds", readerKey), redirected)
	for _, method := range []string{"PUT", "DELETE"} {
		for _, path := range []string{"/v1/feeds/counters", "/v1/icons/9001", "/v1/feeds/8001/icon", "/v1/categories/7001/feeds"} {
			add(method+" "+path, send(method, path, "{}", readerKey))
		}
	}
	for _, request := range [][2]string{{"GET", "/v1/feeds"}, {"GET", "/v1/feeds/counters"}, {"GET", "/v1/feeds/8001"}, {"PUT", "/v1/feeds/8001"}, {"DELETE", "/v1/feeds/8001"}, {"PUT", "/v1/feeds/8001/mark-all-as-read"}, {"GET", "/v1/feeds/8001/icon"}, {"GET", "/v1/icons/9001"}, {"GET", "/v1/categories/7001/feeds"}} {
		add(request[0]+" "+request[1]+" without a login", bare(request[0], request[1]))
		add(request[0]+" "+request[1]+" with a wrong key", send(request[0], request[1], `{"title":"x"}`, "X-Auth-Token: wrong"))
	}

	lists("at the start")
	add("feeds of the twin", get("/v1/categories/7051/feeds", twinKey))
	for _, path := range []string{"/v1/categories/7052/feeds", "/v1/feeds"} {
		out = append(out, exchange{name: "feeds with the same titles, " + path, request: get(path, twinKey), hasTies: true})
	}
	add("feeds, packed", get("/v1/feeds", readerKey, "Accept-Encoding: gzip"))
	numbers := []string{"8001", "+8001", "08001", "%38001", "8002", "8003", "8008", "8021", "8022", "8023", "8031", "8101", "8102", "8103", "8104", "8105", "8106", "8107", "99", "0", "-1", "x", "8001x", "9223372036854775808"}
	for _, id := range numbers {
		each("feed "+id, func(key string) string { return get("/v1/feeds/"+id, key) }, "")
		each("icon of feed "+id, func(key string) string { return get("/v1/feeds/"+id+"/icon", key) }, "")
	}
	for _, id := range []string{"9001", "9002", "9003", "9004", "9005", "9101", "9200", "+9001", "99", "0", "-1", "x", "9223372036854775808", "9223372036854775807"} {
		each("icon "+id, func(key string) string { return get("/v1/icons/"+id, key) }, "")
	}
	add("largest icon", get("/v1/icons/9300", travellerKey))
	add("large icon, packed", get("/v1/icons/9200", readerKey, "Accept-Encoding: gzip"))
	odd("icon without its content", bare("HEAD", "/v1/icons/9200", readerKey), redirected)
	for _, id := range []string{"7001", "7011", "99", "0", "-1", "x", "9223372036854775808"} {
		each("feeds of category "+id, func(key string) string { return get("/v1/categories/"+id+"/feeds", key) }, "")
	}
	odd("icon without an external id", get("/v1/icons/9006", readerKey), unreadable)
	odd("icon without an external id, by its feed", get("/v1/feeds/8006/icon", readerKey), unreadable)
	for _, path := range []string{"/v1/feeds/9223372036854775807", "/v1/feeds/9223372036854775807/icon"} {
		add(path, get(path, readerKey))
	}
	odd("category with a number that is too large", get("/v1/categories/9223372036854775807/feeds", readerKey), wideNumber)

	for _, id := range []string{"8001", "+8002", "8021", "99", "0", "x"} {
		for _, body := range []string{`{}`, `{`, `{"title":"changed ` + id + `"}`, `{"title":""}`} {
			each("change of "+id+" with "+body, func(key string) string { return change(id, body, key) }, "")
		}
	}
	for _, kind := range []string{"", "text/plain"} {
		for _, id := range []string{"8001", "99", "0"} {
			add("change of "+id+" with type "+kind, sendAs(kind, "PUT", "/v1/feeds/"+id, `{"title":"type"}`, readerKey))
		}
	}
	// The change writes the times again, and these are others than before for some of them.
	for id := 8001; id <= 8014; id++ {
		add(fmt.Sprintf("feed %d is written again", id), change(fmt.Sprint(id), `{}`, readerKey))
	}
	for id := 8041; id <= 8044; id++ {
		why := ""
		if id > 8042 {
			why = serverError
		}
		odd(fmt.Sprintf("feed %d", id), get(fmt.Sprintf("/v1/feeds/%d", id), historianKey), why)
		odd(fmt.Sprintf("feed %d is written again", id), change(fmt.Sprint(id), `{}`, historianKey), why)
	}
	odd("feeds of the historian", get("/v1/feeds", historianKey), serverError)
	add("feed of the traveller is written again", change("8031", `{"title":"home"}`, travellerKey))

	for _, field := range []string{"feed_url", "site_url", "title", "description", "scraper_rules", "rewrite_rules", "blocklist_rules", "urlrewrite_rules", "keeplist_rules", "block_filter_entry_rules", "keep_filter_entry_rules", "user_agent", "cookie", "username", "password", "proxy_url"} {
		for _, value := range []string{`null`, `""`, `" "`, `"<b>\u2028&\" \\ é"`, `1`, `["a"]`, `{}`, `true`} {
			add(fmt.Sprintf("change of %s to %s", field, value), change("8001", fmt.Sprintf(`{%q:%s}`, field, value), readerKey))
		}
	}
	for _, field := range []string{"crawler", "ignore_entry_updates", "disabled", "no_media_player", "ignore_http_cache", "allow_self_signed_certificates", "fetch_via_proxy", "hide_globally", "disable_http2"} {
		for _, value := range []string{`false`, `null`, `true`, `"true"`, `1`, `null`} {
			add(fmt.Sprintf("change of %s to %s", field, value), change("8001", fmt.Sprintf(`{%q:%s}`, field, value), readerKey))
		}
	}
	for _, value := range []string{"7002", "7001", "null", "0", "-1", "99", "7011", "7021", "7001.5", "1e3", `"7001"`, "9223372036854775808", "true", "[]"} {
		add("change of category_id to "+value, change("8002", `{"category_id":`+value+`}`, readerKey))
	}
	odd("change of category_id to a number that is too large", change("8002", `{"category_id":9223372036854775807}`, readerKey), wideNumber)
	add("the category of the reader for a feed of the neighbour", change("8021", `{"category_id":7001}`, neighbourKey))
	add("a feed in the category of the reader goes home", change("8023", `{"category_id":7011}`, neighbourKey))
	for _, body := range []string{
		`null`, `[]`, `"a"`, ``, `{"id":1,"user_id":1102,"title":"other ids"}`, `{"title":"first","title":"last"}`, `{"title":"kept","title":null}`, `{"TITLE":"case","Category_ID":7001}`, `{"language":"de","etag_header":"new","parsing_error_count":5,"ntfy_enabled":false,"webhook_url":"https://other.example/"}`,
		`{"checked_at":"2020-01-01T00:00:00Z","next_check_at":"x"}`, `{"category":{"id":7002}}`, `{"title":"more"} x`, `{"title":"bad",}`, `{"title":"<b>&\u2028","description":"lone \ud800"}`, "{\"title\":\"bytes \xff\"}",
		`{"feed_url":"","site_url":"","title":"","category_id":99}`, `{"site_url":"","title":"","category_id":99}`, `{"title":"","category_id":99}`, `{"category_id":99,"blocklist_rules":"("}`, `{"blocklist_rules":"(","keeplist_rules":"("}`, `{"keeplist_rules":"(","rewrite_rules":"x"}`,
		`{"rewrite_rules":"x","scraper_rules":"<"}`, `{"scraper_rules":"<","urlrewrite_rules":"x"}`, `{"urlrewrite_rules":"x","block_filter_entry_rules":"x"}`, `{"block_filter_entry_rules":"x","keep_filter_entry_rules":"x"}`, `{"keep_filter_entry_rules":"x","proxy_url":"x"}`,
	} {
		add(fmt.Sprintf("change with %.60q", body), change("8003", body, readerKey))
	}
	odd("change with a zero", change("8003", `{"description":"a\u0000"}`, readerKey), serverError)
	for _, address := range []string{
		"https://example.org/2", "https://example.org/1", "https://EXAMPLE.org/2", "https://example.org/22", "http://example.org", "https://", "http://:80/", "http:///x", "HTTP://example.org/x", "ftp://example.org/", "//example.org/", "/feed", "example.org", "https://exa mple.org/", "https://example.org/a b",
		"https://example.org/%zz", "https://user:secret@example.org/é?a=b#c", "https://[::1]/", "https://[::1/", "https://example.org:x/", " https://example.org/", "https://example.org/\n", "https://example.org/<b>&",
	} {
		add(fmt.Sprintf("feed at %q", address), change("8003", `{"feed_url":`+inJSON(address)+`}`, readerKey))
		add(fmt.Sprintf("site at %q", address), change("8003", `{"site_url":`+inJSON(address)+`}`, readerKey))
	}
	for _, proxy := range []string{
		"http://proxy.example:8080", "https://user:secret@proxy.example", "socks5://127.0.0.1:1080", "socks5h://proxy.example", "socks4://proxy.example", "SOCKS5://proxy.example", "http://", "http:///x", "http://:80", "https://user:secret@", "proxy.example:80", "http://pro xy/", "http://[::1", "ftp://proxy.example", "http://proxy.example/%zz", "http:proxy.example",
	} {
		add(fmt.Sprintf("proxy at %q", proxy), change("8003", `{"proxy_url":`+inJSON(proxy)+`}`, readerKey))
	}

	rules := func(field, value, why string) {
		odd(fmt.Sprintf("%s of %.60q", field, value), change("8003", `{"`+field+`":`+inJSON(value)+`}`, readerKey), why)
	}
	for _, pattern := range []string{"(?i)a|b", "(", "[a-z", "a{1001}", `\d+`, `\é`, "(?=a)", "a**", "^$"} {
		rules("blocklist_rules", pattern, "")
		rules("keeplist_rules", pattern, "")
		rules("urlrewrite_rules", `rewrite("`+pattern+`"|"$1")`, "")
	}
	for _, rule := range []string{`rewrite("a"|"b")`, ` rewrite("a"|"b")`, "rewrite(\"a\"|\"b\")\n", `rewrite("a"|"")`, `rewrite(""|"b")`, `rewrite("a"|"b"|"c")`, `rewrite("a","b")`, `rewrite('a'|'b')`, "rewrite(\"a\nb\"|\"c\")", "\u00a0"} {
		rules("urlrewrite_rules", rule, "")
	}
	for _, rule := range []string{"EntryTitle=ads", "EntryTitle=(", "EntryDate=max-age:3d", "EntryNothing=a", "EntryTitle", "EntryTitle=a\n\nEntryURL=", "\n", " "} {
		rules("block_filter_entry_rules", rule, "")
		rules("keep_filter_entry_rules", rule, "")
	}
	for _, rule := range []string{
		"nl2br", "nl2br, add_image_title", `remove(".ads, #id > p:not(.a)")`, `replace("a"|"b"),replace_title("(?i)a"|"$1")`, "base64_decode", `base64_decode(".x")`, `nl2br("ignored")`, "NL2BR", "unknown", "nl2br unknown", "é", "x٣", "replace", `replace("a")`, "remove", "remove()", `remove("")`,
		`"orphan"`, `remove("a`, "remove(\"a\nb\")", `remove("\.")`, `remove("\ud800")`, `remove("a\\.b")`, `remove("a >")`, `remove("a:x")`, `remove("a::before")`, `remove("\x80=")`, `remove("a)")`, "1_", "0x", "089", "'a'", "'ab'", "/* comment */ nl2br", "/* open", "// comment", "`raw`", "`open", "\ufeffnl2br", "a\x00", "\nnl2br\n  \"a\\q\"", "", " ", "()",
	} {
		rules("rewrite_rules", rule, "")
	}
	rules("rewrite_rules", `replace("("|"b")`, patternWords)
	rules("rewrite_rules", `replace_title("a**"|"b")`, patternWords)
	rules("rewrite_rules", `remove("p:matches([)")`, "")
	for _, pattern := range []string{`\xff`, `a\xff`, `[\xff]`, `(?P<\xff>a)`, `(\xff`} {
		rules("rewrite_rules", `replace("`+pattern+`"|"b")`, patternWords)
	}
	for _, selector := range []string{
		"p", "div.a > p:first-child, #id", "*|*", "a[href^='/x' i]", "a[b#=(x)]", ":nth-child(2n+1)", ":nth-child(odd)", ":has(> a)", ":contains(\"x\")", "p:not(.a:not(.b))", "<", "p >", "> p", "p,", ",p", "p:unknown", "p::x", "p::before", "p[", "p[a", "p[a=", "p[a=']", "p[a<b]", "p[a@=b]", "p[a=b c]", "p:not(", "p:not(a", ":nth-child(x)", ":nth-child(2",
		":nth-child(99999999999999999999)", "p)", "p) é\x01", "#", ".", ".1", "\\", "\\\n", "a /* b */ c", "a /* b", ":lang(de", ":contains()", " ", "é", "a\\é::é",
		strings.Repeat(":not(", 1000) + "a" + strings.Repeat(")", 1000), strings.Repeat(":not(", 1001) + "a" + strings.Repeat(")", 1001), strings.Repeat(":not(", 100_000),
	} {
		rules("scraper_rules", selector, "")
	}
	rules("scraper_rules", "a[b#=(x]", "")
	rules("scraper_rules", "a[b#=*]", patternWords)
	rules("scraper_rules", ":matches((?=a))", patternWords)
	lists("after the changes")

	for _, id := range []string{"0", "x", "-1", "99", "9223372036854775808", "9223372036854775807", "8001", "8001", "8008", "8021", "8022"} {
		each("mark as read "+id, func(key string) string { return bare("PUT", "/v1/feeds/"+id+"/mark-all-as-read", key) }, "")
	}
	add("mark as read with a body", send("PUT", "/v1/feeds/8002/mark-all-as-read", `{`, readerKey))
	lists("after some are read")

	for _, id := range []string{"0", "x", "-1", "99", "9223372036854775808", "9223372036854775807", "8001", "8001", "+8002", "8022"} {
		each("remove "+id, func(key string) string { return bare("DELETE", "/v1/feeds/"+id, key) }, "")
	}
	add("change of a removed one", change("8001", `{"title":"x"}`, readerKey))
	add("mark a removed one as read", bare("PUT", "/v1/feeds/8001/mark-all-as-read", readerKey))
	add("icon of a removed feed", get("/v1/icons/9001", readerKey))
	add("the same icon of another feed", get("/v1/icons/9001", neighbourKey))
	add("the address of a removed one", change("8003", `{"feed_url":"https://example.org/1"}`, readerKey))
	lists("at the end")
	return out
}

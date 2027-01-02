package main

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
)

// tables are queries whose rows both databases have to agree on after each request that can change something. They name
// what differs each time only by its kind. A time in braces is from before the database was filled, or from the start of the setting.
var tables = []string{
	`SELECT to_jsonb(u) || jsonb_build_object('password', CASE WHEN password LIKE '$2a$10$%' THEN 'hash of ' || length(password) ELSE password END,
		'last_login_at', CASE WHEN last_login_at >= '{started}' THEN 'now' WHEN last_login_at >= '{created}' THEN 'earlier' ELSE last_login_at::text END) FROM users u ORDER BY id`,
	`SELECT to_jsonb(k) || jsonb_build_object('token_hash', length(token_hash),
		'created_at', CASE WHEN created_at >= '{started}' THEN 'now' WHEN created_at >= '{created}' THEN 'earlier' ELSE created_at::text END,
		'last_used_at', CASE WHEN last_used_at >= '{started}' THEN 'now' WHEN last_used_at >= '{created}' THEN 'earlier' ELSE last_used_at::text END) FROM api_keys k ORDER BY id`,
	`SELECT to_jsonb(c) FROM categories c ORDER BY id`,
	`SELECT to_jsonb(i) FROM integrations i ORDER BY user_id`,
	`SELECT to_jsonb(s) FROM web_sessions s WHERE user_id IS NOT NULL ORDER BY id`,
	`SELECT to_jsonb(e) || jsonb_build_object('published_at', CASE WHEN published_at BETWEEN now() - interval '1 day' AND now() + interval '1 day' THEN 'near' ELSE published_at::text END, 'changed_at', CASE WHEN changed_at >= '{started}' THEN 'now' WHEN changed_at >= '{created}' THEN 'earlier' ELSE changed_at::text END, 'created_at', CASE WHEN created_at >= '{started}' THEN 'now' WHEN created_at >= '{created}' THEN 'earlier' ELSE created_at::text END) FROM entries e ORDER BY id`,
	`SELECT to_jsonb(e) FROM enclosures e ORDER BY id`,
	`SELECT to_jsonb(f) || jsonb_build_object('checked_at', CASE WHEN checked_at BETWEEN '{created}' AND now() THEN 'recent' ELSE checked_at::text END, 'next_check_at', CASE WHEN next_check_at BETWEEN '{created}' AND now() THEN 'recent' WHEN next_check_at > now() THEN 'after ' || round(extract(epoch FROM next_check_at - checked_at) / 60) || ' minutes' ELSE next_check_at::text END) FROM feeds f ORDER BY id`,
	`SELECT to_jsonb(i) || jsonb_build_object('content', CASE WHEN length(content) < 100 THEN md5(content) ELSE length(content) || ' bytes' END) FROM icons i ORDER BY id`,
	`SELECT to_jsonb(fi) FROM feed_icons fi ORDER BY feed_id, icon_id`,
}

// prepared are rows that no request can make yet.
var prepared = []string{
	"INSERT INTO categories (user_id, title) VALUES (2, 'All')",
	"INSERT INTO integrations (user_id) VALUES (2)",
	`INSERT INTO feeds (user_id, category_id, title, feed_url, site_url, checked_at, next_check_at)
		SELECT user_id, id, 'feed of ' || user_id, 'https://example.org/' || user_id, 'https://example.org/', '2025-01-02', '2025-01-02' FROM categories WHERE title = 'All' AND user_id < 3`,
	`INSERT INTO entries (user_id, feed_id, hash, published_at, title, url, status, changed_at, created_at)
		SELECT user_id, id, n || '', '2025-01-02', 'entry ' || n, 'https://example.org/' || n, (CASE WHEN n = 3 THEN 'read' ELSE 'unread' END)::entry_status, '2025-01-02', '2025-01-02'
		FROM feeds, generate_series(1, 4) n`,
	"UPDATE users SET last_login_at = '2024-07-01 21:30:00.25+00' WHERE id = 2",
	"UPDATE users SET last_login_at = '0099-07-01 21:30:00+00' WHERE id = 4",
	`INSERT INTO web_sessions (id, user_id, secret_hash, user_agent, ip, created_at)
		SELECT n || ' of ' || id, id, sha256('secret'), '', '127.0.0.1', '2025-01-02' FROM users, generate_series(1, 2) n WHERE id < 3`,
	"UPDATE integrations SET pinboard_enabled = true WHERE user_id = 1",
	"INSERT INTO api_keys (user_id, token_hash, description) VALUES (2, sha256('key of nobody'), 'Éa'), (2, sha256('other key'), 'b')",
}

// tableRows returns all rows of the tables as JSON.
func (s *side) tableRows() ([]string, error) {
	var out []string
	times := strings.NewReplacer("{created}", s.created, "{started}", s.started)
	for _, query := range tables {
		rows, err := s.store.Query(times.Replace(query))
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var row string
			if err := rows.Scan(&row); err != nil {
				return nil, err
			}
			out = append(out, row)
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

const (
	rowOfMiniflux = "row, Miniflux: "
	ourRow        = "\n  row, ours:     "
)

func differencesInTables(sides []*side) ([]string, error) {
	expected, err := sides[0].tableRows()
	if err != nil {
		return nil, err
	}
	actual, err := sides[1].tableRows()
	if err != nil {
		return nil, err
	}
	for at := range max(len(expected), len(actual)) {
		if at >= len(expected) || at >= len(actual) {
			return []string{fmt.Sprintf("rows: Miniflux %d, ours %d", len(expected), len(actual))}, nil
		}
		if expected[at] != actual[at] {
			return []string{rowOfMiniflux + expected[at] + ourRow + actual[at]}, nil
		}
	}
	return nil, nil
}

// send returns a request with this body as JSON.
func send(method, path, body string, headers ...string) string {
	return sendAs("application/json", method, path, body, headers...)
}

func sendAs(kind, method, path, body string, headers ...string) string {
	if kind != "" {
		headers = append(headers, "Content-Type: "+kind)
	}
	return bare(method, path, append(headers, fmt.Sprintf("Content-Length: %d", len(body)))...) + body
}

func chunked(method, path string, chunks []string, headers ...string) string {
	out := bare(method, path, append(headers, "Content-Type: application/json", "Transfer-Encoding: chunked")...)
	for _, chunk := range chunks {
		out += fmt.Sprintf("%x\r\n%s\r\n", len(chunk), chunk)
	}
	return out + "0\r\n\r\n"
}

// changes returns requests that depend on what the ones before them did.
func changes() []exchange {
	var out []exchange
	add := func(name, request string) { out = append(out, exchange{name: name, request: request}) }
	odd := func(name, request, why string) {
		out = append(out, exchange{name: name, request: request, differs: why})
	}
	admin, nobody := "X-Auth-Token: "+apiKey, "X-Auth-Token: key of nobody"
	all := func(name, method, path, body string) {
		for _, sender := range [][2]string{{"administrator", admin}, {"user", nobody}} {
			if body == "" {
				add(name+" as "+sender[0], bare(method, path, sender[1]))
			} else {
				add(name+" as "+sender[0], send(method, path, body, sender[1]))
			}
		}
	}

	for _, path := range []string{"/v1/api-keys", "/v1/api-keys/1", "/v1/api-keys/", "/v1/api-keys/1/2"} {
		for _, method := range []string{"GET", "HEAD", "POST", "PUT", "DELETE", "PATCH", "OPTIONS"} {
			if path == "/v1/api-keys/1" && method == "DELETE" {
				continue
			}
			add(method+" "+path, bare(method, path, admin))
		}
	}
	for at, body := range []string{
		`{"description":"mine"}`, `{"description":"mine"}`, `{"description":"MINE"}`, `{"description":"ÉA"}`, `{"description":"éa"}`, `{"description":"<b>\u2028&\" \\"}`, `{"description":""}`, `{"description":" "}`,
		`{"description":null}`, `{}`, `null`, `[]`, `"a"`, `1`, `true`, ``, ` `, `{`, `{"description":`, `{"description":"a`, `{"description":"zero\u0000"}`, `{"description":"zero\u0000"`, `{"description":1}`, `{"description":"two"}{"description":"three"}`,
		`{"Description":"case"}`, `{"description":"first","description":"last"}`, `{"description":"lone \ud800"}`, "{\"description\":\"bytes \xff\"}", `{"description":"more"} x`, `{"description":"bad",}`, `{'description':1}`,
		`{"description":"` + strings.Repeat("long ", 400) + `"}`,
	} {
		if strings.Contains(body, `zero\u0000"}`) {
			odd("new key with a zero", send("POST", "/v1/api-keys", body, admin), serverError)
			continue
		}
		all(fmt.Sprintf("new key %d", at), "POST", "/v1/api-keys", body)
	}
	add("the new key works", get("/v1/me", "X-Auth-Token: {token}"))
	add("keys", get("/v1/api-keys", admin))
	add("keys of the other user", get("/v1/api-keys", nobody))
	add("keys, packed", get("/v1/api-keys", admin, "Accept-Encoding: gzip"))
	for _, id := range []string{"0", "-1", "abc", "3", "3", "+4", "04", "9223372036854775807", "9223372036854775808", "1_0", "%35", "5%20", "%2F", "é", "%C3%A9", "0x6"} {
		if id == "é" {
			odd("remove key "+id, bare("DELETE", "/v1/api-keys/"+id, admin), transport)
			continue
		}
		for who, key := range []string{admin, nobody} {
			name, request := fmt.Sprintf("remove key %s as user %d", id, who+1), bare("DELETE", "/v1/api-keys/"+id, key)
			switch id {
			case "9223372036854775807":
				odd(name, request, wideNumber)
			case "5%20", "%2F":
				odd(name, request, oddPath)
			default:
				add(name, request)
			}
		}
	}
	for _, kind := range []string{
		"", "application/json", "APPLICATION/JSON", "application/json; charset=utf-8", "application/json;charset", "application/json; a=b; a=c", "application/json ; x=\"y\"", "text/json", "application/json,text/html", "application/x-www-form-urlencoded",
		" application/json ", "application/json;", "application/json; =x", "application/json/x", "/json", "application/",
	} {
		add("new key with type "+kind, sendAs(kind, "POST", "/v1/api-keys", `{"description":"type `+kind+`"}`, admin))
		add("new key with type "+kind+" and no body", sendAs(kind, "POST", "/v1/api-keys", "", admin))
	}
	add("new key with two types", sendAs("text/plain", "POST", "/v1/api-keys", `{"description":"two types"}`, admin, "Content-Type: application/json"))
	add("new key in pieces", chunked("POST", "/v1/api-keys", []string{`{"descr`, `iption":"pieces"}`, " trailing"}, admin))
	add("new key with a password", send("POST", "/v1/api-keys", `{"description":"by password"}`, "Authorization: "+basic(adminName, adminPassword)))
	add("new key with a wrong password", send("POST", "/v1/api-keys", `{"description":"wrong"}`, "Authorization: "+basic(adminName, "wrong")))
	add("new key with a wrong key", send("POST", "/v1/api-keys", `{"description":"wrong"}`, "X-Auth-Token: wrong"))
	add("new key without a login", send("POST", "/v1/api-keys", `{"description":"wrong"}`))

	// The limit in this setting is 1 MiB.
	const limit = 1 << 20
	filler := func(size int) string {
		start := `{"other":"`
		return start + strings.Repeat("a", size-len(start)-len(`"}`)) + `"}`
	}
	for _, part := range []string{"", "{", `{"description":"cut"`, "x"} {
		cut := strings.TrimSuffix(send("POST", "/v1/api-keys", part+"~", admin), "~")
		chunk := bare("POST", "/v1/api-keys", admin, "Content-Type: application/json", "Transfer-Encoding: chunked") + fmt.Sprintf("%x\r\n%s", len(part)+1, part)
		for _, request := range []string{cut, chunk} {
			out = append(out, exchange{name: "body that ends after " + part, request: request, ends: true, differs: cutBody})
		}
	}
	out = append(out, exchange{name: "body that ends, without a login", request: strings.TrimSuffix(send("POST", "/v1/api-keys", "{}"), "}"), ends: true})
	add("longest body", send("POST", "/v1/api-keys", filler(limit), admin))
	odd("body with one byte too much", send("POST", "/v1/api-keys", filler(limit+1), admin), tooLong)
	odd("body that is far too long", send("POST", "/v1/api-keys", filler(3*limit), admin), tooLong)
	odd("body that is too long with a wrong key", send("POST", "/v1/api-keys", filler(limit+1), "X-Auth-Token: wrong"), tooLong)
	odd("body that is too long with another type", sendAs("text/plain", "POST", "/v1/api-keys", filler(limit+1), admin), tooLong)
	add("longest body in pieces", chunked("POST", "/v1/api-keys", []string{filler(limit)}, admin))
	add("body in pieces with one byte too much", chunked("POST", "/v1/api-keys", []string{filler(limit + 1)}, admin))
	add("body in pieces that is too long after a mistake", chunked("POST", "/v1/api-keys", []string{"x", filler(limit)}, admin))
	return out
}

// padded returns a valid body of this size that changes nothing.
func padded(size int) string {
	const start, end = `{"other":"`, `"}`
	return start + strings.Repeat("a", size-len(start)-len(end)) + end
}

// longSettings returns requests with bodies and patterns near the limits.
func longSettings() []exchange {
	const limit = 1 << 20
	admin := "X-Auth-Token: " + apiKey
	out := []exchange{}
	for _, page := range []struct{ method, path string }{{"PUT", "/v1/users/1"}, {"POST", "/v1/users"}, {"POST", "/v1/api-keys"}, {"POST", "/v1/categories"}, {"PUT", "/v1/categories/1"}, {"POST", "/v1/feeds"}, {"PUT", "/v1/feeds/8003"}} {
		name := page.method + " " + page.path
		out = append(out,
			exchange{name: name + " slightly below the limit", request: send(page.method, page.path, padded(limit-1), admin)},
			exchange{name: name + " at the limit", request: send(page.method, page.path, padded(limit), admin)},
			exchange{name: name + " slightly above the limit", request: send(page.method, page.path, padded(limit+1), admin), differs: smallBody},
			exchange{name: name + " slightly below the limit in pieces", request: chunked(page.method, page.path, []string{padded(limit - 1)}, admin)},
			exchange{name: name + " slightly above the limit in pieces", request: chunked(page.method, page.path, []string{padded(limit + 1)}, admin), differs: smallBody},
		)
	}
	var pieces []string
	for rest := padded(limit); rest != ""; rest = rest[min(128, len(rest)):] {
		pieces = append(pieces, rest[:min(128, len(rest))])
	}
	out = append(out, exchange{name: "pieces of 128 bytes", request: chunked("PUT", "/v1/users/1", pieces, admin)})
	out = append(out, exchange{name: "many small pieces", request: chunked("PUT", "/v1/users/1", strings.Split(padded(limit/2), ""), admin), differs: smallPieces})

	pattern := func(name, text, why string) {
		out = append(out, exchange{name: name, request: send("PUT", "/v1/users/1", `{"keep_filter_entry_rules":"EntryTitle=`+text+`"}`, admin), differs: why},
			// Only one of them may have taken the pattern.
			exchange{name: "no rules after " + name, request: send("PUT", "/v1/users/1", `{"keep_filter_entry_rules":""}`, admin)})
	}
	start := strings.Repeat("ab", 1000)
	pattern("alternatives with the same start", "(?:"+start+"c|"+start+"d){1000}", patternSize)
	pattern("alternatives with another start", "(?:c"+start+"|d"+start+"){1000}", "")
	// Go puts each of these into the one before it: 500 of them are as deep as it allows.
	nested := make([]string, 501)
	for at := range nested {
		nested[at] = strings.Repeat("a", at+1)
	}
	pattern("alternatives inside each other", strings.Join(nested[:500], "|"), "")
	pattern("too many alternatives inside each other", strings.Join(nested, "|"), patternSize)
	pattern("many classes", strings.Repeat(`\\pL`, 60000), "")
	return out
}

// changesOfUsers returns requests about the users. The first new one gets the id 5.
func changesOfUsers() []exchange {
	var out []exchange
	add := func(name, request string) { out = append(out, exchange{name: name, request: request}) }
	odd := func(name, request, why string) {
		out = append(out, exchange{name: name, request: request, differs: why})
	}
	admin, nobody := "X-Auth-Token: "+apiKey, "X-Auth-Token: key of nobody"
	// Each of the two can have a reason for a difference, or both the first one.
	each := func(name string, request func(key string) string, why ...string) {
		out = append(out, exchange{name: name + " as administrator", request: request(admin)}, exchange{name: name + " as user", request: request(nobody)})
		for at := range why {
			out[len(out)-2+at].differs = why[at]
		}
	}

	for _, path := range []string{"/v1/users", "/v1/users/", "/v1/users/2", "/v1/users/2/mark-all-as-read", "/v1/users/2/other", "/v1/users//mark-all-as-read", "/v1/integrations/status", "/v1/integrations", "/v1/integrations/"} {
		for _, method := range []string{"GET", "HEAD", "POST", "PATCH", "OPTIONS", "TRACE"} {
			var why []string
			if method == "HEAD" && strings.Contains(path, "//") {
				why = []string{redirected, redirected}
			} else if method == "HEAD" && path == "/v1/users" {
				why = []string{redirected}
			}
			each(method+" "+path, func(key string) string { return bare(method, path, key) }, why...)
		}
	}
	add("users, packed", get("/v1/users", admin, "Accept-Encoding: gzip"))
	for _, id := range []string{
		"1", "+1", "01", "0", "-1", "99", "nobody", "NOBODY", "nobody%20", "4", "slow", "9223372036854775807", "9223372036854775808", "1e0", "%31", "a%2Fb", "a%252Fb", "%C3%89", "1/", "%2F",
	} {
		var why []string
		switch id {
		case "9223372036854775807":
			why = []string{wideNumber}
		case "nobody%20", "a%2Fb", "%2F":
			why = []string{oddPath, oddPath}
		}
		each("user "+id, func(key string) string { return get("/v1/users/"+id, key) }, why...)
	}
	odd("user with a zero", get("/v1/users/a%00b", admin), oddPath)

	// A name that is taken, and mistakes in the order in which they count.
	for at, body := range []string{
		`{"username":"ada","password":"secret1"}`, `{"username":"ada","password":"secret1"}`, `{"username":"ADA","password":"x"}`, `{"username":"a b","password":"x"}`, `{"username":"ok","password":"12345"}`, `{"username":"","password":""}`, `{"password":"secret1"}`, `{}`, `null`,
		`{"username":"Grace.Hopper@example_1-ß","password":"ключ12","is_admin":true,"google_id":"g\"1","openid_connect_id":"o<1>"}`, `{"username":"short","password":"é€"}`, `{"username":"long","password":"` + strings.Repeat("x", 72) + `"}`,
		`{"username":"longer","password":"` + strings.Repeat("x", 73) + `"}`, `{"username":1}`, `{"username":"x","is_admin":"yes"}`, `{"username":"x","is_admin":1}`, `{"username":"nul","password":"a\u0000b\u0000c"}`, `{"username":"nul\u0000","password":"secret1"}`,
		`{"username":"admin","password":"secret1","is_admin":false}`, `{"USERNAME":"kelvin","Password":"secret1","\u212A":1}`, `{"username":"x²½Ⅷ٣","password":"secret1"}`, `{"username":"a\u0345","password":"secret1"}`, `{"username":"İstanbul","password":"secret1"}`, `{"username":"ÀÉ","password":"secret1"}`, `{"username":"àé","password":"secret1"}`,
		`{"username":"same id","google_id":"g"}`, `{"username":"ada2","password":"secret1","google_id":"g\"1"}`, `{"username":"zero","password":"secret1","google_id":"\u0000"}`, `{"username":"` + strings.Repeat("n", 3000) + `","password":"secret1"}`,
	} {
		var why []string
		if at == 12 || at == 26 || at == 27 {
			why = []string{serverError}
		}
		each(fmt.Sprintf("new user %d", at), func(key string) string { return send("POST", "/v1/users", body, key) }, why...)
	}
	for _, login := range [][2]string{{"ada", "secret1"}, {"ADA", "secret1"}, {"ada ", "secret1"}, {"long", strings.Repeat("x", 72)}, {"grace.hopper@example_1-ß", "ключ12"}, {"nul", "a\x00b\x00c"}} {
		add("login as "+login[0], get("/v1/me", "Authorization: "+basic(login[0], login[1])))
	}
	for _, kind := range []string{"", "text/plain"} {
		for _, method := range []string{"POST /v1/users", "PUT /v1/users/2", "PUT /v1/users/0", "PUT /v1/users/99", "PUT /v1/users/1"} {
			verb, path, _ := strings.Cut(method, " ")
			each(method+" with type "+kind, func(key string) string { return sendAs(kind, verb, path, "{}", key) })
		}
	}

	change := func(name, id, body string) {
		each("change "+name+" of "+id, func(key string) string { return send("PUT", "/v1/users/"+id, body, key) })
	}
	for _, id := range []string{"1", "2", "5", "0", "-5", "99", "x", "+2", "9223372036854775808"} {
		change("nothing", id, `{}`)
		change("the theme", id, `{"theme":"dark_serif"}`)
		change("bad JSON", id, `{`)
	}
	change("rights", "2", `{"is_admin":true}`)
	change("rights back", "2", `{"is_admin":false}`)
	change("null", "2", `{"is_admin":null,"theme":null,"entries_per_page":null,"username":null,"password":null}`)
	changes := map[string][]string{
		"username":                {`""`, `" "`, `"Nobody"`, `"NoBody"`, `"admin"`, `"ADMIN"`, `"a/b"`, `"x\u0000"`, `1`, `"nobody"`, `"ÀÉ"`, `"àé"`},
		"password":                {`""`, `"12345"`, `"новый пароль"`, `"` + strings.Repeat("p", 73) + `"`, `"` + strings.Repeat("é", 36) + `"`, `null`, `"again12"`},
		"theme":                   {`""`, `"light_serif"`, `"light_sans_serif"`, `"dark_sans_serif"`, `"system_serif"`, `"system_sans_serif"`, `"Dark_Serif"`, `"dark_serif light_serif"`, `["dark_serif"]`},
		"language":                {`""`, `"tr_TR"`, `"nan_Latn_pehoeji"`, `"en_us"`, `"en"`, `"zh_TW"`},
		"timezone":                {`""`, `"UTC"`, `"Europe/Istanbul"`, `"europe/istanbul"`, `"America/Fortaleza"`, `"America/Fort_Nelson"`, `"America/Port_of_Spain"`, `"America/Porto_Acre"`, `"Atlantic/St_Helena"`, `"Atlantic/Stanley"`, `"Local"`, `"../../etc/passwd"`, `"Asia/Kolkata"`, `"Africa/Abidjan"`, `"Pacific/Yap"`},
		"entry_sorting_direction": {`"asc"`, `"ASC"`, `""`, `"desc"`},
		"entry_sorting_order":     {`"created_at"`, `"published_at"`, `"id"`, `""`},
		"stylesheet":              {`"a{b:\"<c>\"}"`, `""`, `"\u0000"`, `"é\ud800"`},
		"custom_js":               {`"alert(1)</script>"`, `"$1 ' \\ %s"`, `""`},
		"external_font_hosts": {
			`"fonts.example.org"`, `"  a.example   b.example"`, `"  a.example b.example  "`, `"\u00a0A.Example\n"`, `""`, `" "`, `"localhost"`, `"a.b-"`, `"-a.example"`, `"a_b.example"`, `"*.example"`, `"1.2.3.4"`, `"é.example"`, `"xn--9ca.example"`, `"a..example"`,
			`"` + strings.Repeat("a", 63) + `.example"`, `"` + strings.Repeat("a", 64) + `.example"`, `"` + strings.Repeat("a.", 125) + `com"`, `"` + strings.Repeat("a.", 126) + `com"`, `"a.b.c1"`, `"a.` + strings.Repeat("c", 200) + `"`,
		},
		"entries_per_page":                     {`0`, `1`, `1000`, `1001`, `-1`, `1.5`, `1e2`, `100.0`, `"5"`, `9223372036854775808`, `100`},
		"keyboard_shortcuts":                   {`false`, `true`, `0`},
		"show_reading_time":                    {`false`, `"x"`},
		"entry_swipe":                          {`false`, `{}`},
		"gesture_nav":                          {`"none"`, `"tap"`, `"swipe"`, `"Tap"`},
		"display_mode":                         {`"fullscreen"`, `"standalone"`, `"minimal-ui"`, `"browser"`, `"other"`},
		"default_reading_speed":                {`0`, `1`, `2147483647`, `2147483648`, `-5`, `265`},
		"cjk_reading_speed":                    {`0`, `1`, `99999999999`, `500`},
		"default_home_page":                    {`"unread"`, `"starred"`, `"history"`, `"feeds"`, `"categories"`, `"home"`},
		"categories_sorting_order":             {`"alphabetical"`, `"unread_count"`, `"count"`},
		"mark_read_on_view":                    {`false`, `null`},
		"mark_read_on_media_player_completion": {`true`, `[]`},
		"media_playback_rate":                  {`0.25`, `0.2499999999999999999999`, `4`, `4.0000000000000001`, `4.1`, `1.1`, `0.30000000000000004`, `3e0`, `1e-9`, `1e999`, `"1"`, `2.5000000000000000000001`, `1`},
		"always_open_external_links":           {`true`},
		"open_external_links_in_new_tab":       {`false`},
		"google_id":                            {`"ignored"`},
		"id":                                   {`1`},
		"block_filter_entry_rules":             filterRules, "keep_filter_entry_rules": filterRules,
	}
	for _, name := range slices.Sorted(maps.Keys(changes)) {
		for _, value := range changes[name] {
			why := ""
			if strings.Contains(value, `\u0000`) && name != "username" || strings.Contains(value, strings.Repeat("p", 73)) || strings.Contains(name, "reading_speed") && len(value) > 9 && value != "2147483647" {
				why = serverError
			}
			odd("change "+name+" to "+value, send("PUT", "/v1/users/2", `{"`+name+`":`+value+`}`, nobody), why)
		}
	}
	add("several mistakes", send("PUT", "/v1/users/2", `{"theme":"x","language":"x","password":"x","entries_per_page":0}`, nobody))
	add("the last mistakes", send("PUT", "/v1/users/2", `{"media_playback_rate":9,"external_font_hosts":"x","keep_filter_entry_rules":"x","block_filter_entry_rules":"y"}`, nobody))
	add("all at once", send("PUT", "/v1/users/2", `{"username":"Somebody","password":"another1","theme":"dark_serif","language":"de_DE","timezone":"Asia/Kathmandu","entry_sorting_direction":"asc","stylesheet":"s","custom_js":"j","entries_per_page":7,"display_mode":"browser"}`, nobody))
	add("login with the new name", get("/v1/me", "Authorization: "+basic("somebody", "another1")))
	add("login with the old name", get("/v1/me", "Authorization: "+basic("nobody", "another1")))

	add("time zone of the administrator", send("PUT", "/v1/users/1", `{"timezone":"Asia/Kathmandu"}`, admin))
	for _, path := range []string{"/v1/users", "/v1/users/4", "/v1/users/slow", "/v1/users/2"} {
		add("in this time zone, "+path, get(path, admin))
	}
	add("another time zone", send("PUT", "/v1/users/1", `{"timezone":"America/New_York"}`, admin))
	for _, path := range []string{"/v1/users/4", "/v1/users/3"} {
		add("in the other time zone, "+path, get(path, admin))
	}

	for _, id := range []string{"0", "-2", "x", "99", "1", "2", "9223372036854775808"} {
		each("mark as read "+id, func(key string) string { return bare("PUT", "/v1/users/"+id+"/mark-all-as-read", key) })
	}
	add("mark as read again", bare("PUT", "/v1/users/2/mark-all-as-read", nobody))
	for _, id := range []string{"0", "x", "99", "1", "3", "3", "5", "+6"} {
		each("remove user "+id, func(key string) string { return bare("DELETE", "/v1/users/"+id, key) })
	}
	add("remove the other user", bare("DELETE", "/v1/users/2", admin))
	add("the key of a removed user", get("/v1/me", nobody))
	add("a new user with the name of the removed one", send("POST", "/v1/users", `{"username":"nobody","password":"secret1"}`, admin))
	add("users at the end", get("/v1/users", admin))
	return out
}

// filterRules are values for the rules that choose entries, as JSON.
var filterRules = []string{
	`""`, `" \n "`, `"EntryTitle=(?i)x"`, `"x"`, `"=x"`, `"EntryTitle"`, `"EntryTitles"`, `"entrytitle=x"`, `"EntryTitle="`, `"EntryTitle = a=b "`, `"EntryTitle=a\n\nEntryURL=b\r\nEntryCommentsURL=c\nEntryContent=d\nEntryAuthor=e\nEntryTag=f\nEntryDate=future"`,
	`"EntryTitle=a\nEntryURL=("`, `"EntryTitle=(?=a)"`, `"EntryTitle=(?<name>a)"`, `"EntryTitle=\\h"`, `"EntryTitle=\\p{Greek}"`, `"EntryTitle=\\p{greek}x{1001}"`, `"EntryTitle=[[:word:]]"`, `"EntryTitle=a**"`,
	`"EntryDate=Future"`, `"EntryDate=before:2024-02-29"`, `"EntryDate=before:2023-02-29"`, `"EntryDate=after:2024-1-1"`, `"EntryDate=between:2024-01-01,2024-01-02"`, `"EntryDate=between:2024-01-01"`, `"EntryDate=between:2024-01-01,2024-01-02,"`, `"EntryDate=before"`, `"EntryDate=before: 2024-01-01"`,
	`"EntryDate=max-age:30d"`, `"EntryDate=max-age:d"`, `"EntryDate=max-age:"`, `"EntryDate=max-age:1h30m"`, `"EntryDate=max-age:-1.5h"`, `"EntryDate=max-age:+3d"`, `"EntryDate=max-age:+-3d"`, `"EntryDate=max-age:1 h"`, `"EntryDate=max-age:99999999999999999999d"`, `"EntryTitle=\u00a0"`, `"EntryTitle=\u0000"`, `"EntryTitle=\ud800"`,
}

// damaged returns requests with bodies that are changed at random places.
func damaged(method, path, key string, bodies []string, count int) []exchange {
	random := rand.New(rand.NewPCG(1, uint64(count)))
	parts := []string{"{", "}", "[", "]", ",", ":", `"`, `\`, `\u12`, `\ud83d`, "null", "true", "1e5", "-", "0", ".5", " ", "\x00", "\xff", "\xe2\x80", "é", `"x":`}
	var out []exchange
	for number := range count {
		body := bodies[random.IntN(len(bodies))]
		for range random.IntN(4) {
			at := random.IntN(len(body) + 1)
			rest := body[min(at+random.IntN(4), len(body)):]
			body = body[:at] + []string{"", parts[random.IntN(len(parts))]}[random.IntN(2)] + rest
		}
		out = append(out, exchange{name: fmt.Sprintf("damaged body %d, %.200q", number, body), request: send(method, path, body, key)})
	}
	return out
}

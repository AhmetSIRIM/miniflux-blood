package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// told is what the server answers for an address whose content changes between two requests.
type told struct {
	status  int
	headers map[string]string
	body    string
	// after says how many seconds from now the headers with a date are, with zone as the name of the time zone if it has one.
	after map[string]int
	zone  string
	// isStrict says that the server answers with 304 to a client that knows the same ETag or date.
	isStrict bool
	// wait is how long the server needs. While it does, it counts who waits for it.
	wait          time.Duration
	waiting, most atomic.Int64
}

func (t *told) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	t.most.Store(max(t.most.Load(), t.waiting.Add(1)))
	time.Sleep(t.wait)
	t.waiting.Add(-1)
	if len(t.after) > 0 {
		// A date has no parts of a second. Near the end of one, the program could count one second less than the other program.
		if part := time.Duration(time.Now().Nanosecond()); part > time.Second/2 {
			time.Sleep(time.Second + 10*time.Millisecond - part)
		}
	}
	for name, value := range t.headers {
		w.Header()[http.CanonicalHeaderKey(name)] = []string{value}
	}
	for name, seconds := range t.after {
		date := time.Now().UTC().Add(time.Duration(seconds) * time.Second).Format(http.TimeFormat)
		if t.zone != "" {
			date = strings.Replace(date, "GMT", t.zone, 1)
		}
		w.Header().Set(name, date)
	}
	status := t.status
	knows := func(header, known string) bool {
		return t.headers[header] != "" && r.Header.Get(known) == t.headers[header]
	}
	if t.isStrict && (knows("ETag", "If-None-Match") || knows("Last-Modified", "If-Modified-Since")) {
		status = http.StatusNotModified
	}
	if status != 0 {
		w.WriteHeader(status)
	}
	if status != http.StatusNotModified && status != http.StatusNoContent {
		w.Write([]byte(t.body))
	}
}

const refresherKey, germanKey, otherLanguageKey = "X-Auth-Token: key of the refresher", "X-Auth-Token: key of the German", "X-Auth-Token: key of the one with another language"

// preparedRefreshes has feeds whose server answers what the requests need, for users with different languages.
func (f *feedServer) preparedRefreshes() []string {
	told := strings.ReplaceAll(f.at("/new/told/"), "'", "''")
	return []string{
		"DELETE FROM users WHERE id > 1100",
		`INSERT INTO users (id, username, password, language, timezone) VALUES (1301, 'refresher', '', 'en_US', 'Europe/Berlin'), (1302, 'the German', '', 'de_DE', 'UTC'), (1303, 'with another language', '', 'xx_XX', 'UTC')`,
		`INSERT INTO api_keys (id, user_id, token_hash, description) VALUES (1301, 1301, sha256('key of the refresher'), ''), (1302, 1302, sha256('key of the German'), ''), (1303, 1303, sha256('key of the one with another language'), '')`,
		"INSERT INTO categories (id, user_id, title) VALUES (7301, 1301, 'All'), (7302, 1302, 'All'), (7303, 1303, 'All')",
		`INSERT INTO feeds (id, user_id, category_id, title, feed_url, site_url, checked_at, next_check_at, parsing_error_count, parsing_error_msg, language)
			SELECT 8300 + number, 1300 + owner, 7300 + owner, 'own title', '` + told + `' || number, site, '2025-07-02', '2025-07-02', errors, CASE WHEN errors > 0 THEN 'it failed' ELSE '' END, 'fr'
			FROM (VALUES (1, 1, 'https://site.example/', 2), (2, 1, '', 0), (3, 2, 'https://site.example/', 5), (4, 3, 'https://site.example/', 0), (5, 1, 'https://site.example/', 0)) f(number, owner, site, errors)`,
		"SELECT setval('feeds_id_seq', 9000), setval('entries_id_seq', 900000), setval('enclosures_id_seq', 90000)",
	}
}

// item returns an entry of an RSS feed. Its name is what it is known by.
func item(name, title, date, content string, files ...string) string {
	out := "<item><guid>" + name + "</guid><link>/" + name + "</link><title>" + title + "</title><pubDate>" + date + "</pubDate><description>" + content + "</description>"
	for _, file := range files {
		out += `<enclosure url="` + file + `" length="5" type="audio/mpeg"/>`
	}
	return out + "</item>"
}

func rss(head string, items ...string) string {
	return "<rss><channel><title>Title of the feed</title><link>https://new-site.example/</link>" + head + strings.Join(items, "") + "</channel></rss>"
}

const oldDate = "Sat, 02 Jan 2021 03:04:05 GMT"

// refreshes returns the settings for the pages that refresh feeds.
func (f *feedServer) refreshes() []setting {
	environment := func(more ...string) []string {
		return append([]string{
			"LOG_LEVEL=debug", "FETCHER_ALLOW_PRIVATE_NETWORKS=1", "HTTP_CLIENT_TIMEOUT=2", "HTTP_CLIENT_MAX_BODY_SIZE=2", "HTTP_PROXY=" + f.plain.URL, "HTTPS_PROXY=" + f.plain.URL,
		}, more...)
	}
	frequency := func(more ...string) []string {
		return environment(append([]string{"POLLING_SCHEDULER=entry_frequency"}, more...)...)
	}
	prepared := f.preparedRefreshes()
	return []setting{
		{name: "refreshes", variables: environment(), prepared: prepared, exchanges: f.refreshesOfOneFeed()},
		{name: "refreshes that fail", variables: environment(), prepared: prepared, exchanges: f.failedRefreshes()},
		{name: "refreshes with samples", variables: environment(), prepared: prepared, exchanges: f.refreshedSamples()},
		{name: "time of the next refresh", variables: environment(), prepared: prepared, exchanges: f.nextRefreshes()},
		{name: "time of the next refresh, other limits", variables: environment("SCHEDULER_ROUND_ROBIN_MIN_INTERVAL=7", "SCHEDULER_ROUND_ROBIN_MAX_INTERVAL=90"), prepared: prepared, exchanges: f.nextRefreshes()},
		{name: "time of the next refresh by entries", variables: frequency(), prepared: prepared, exchanges: f.nextRefreshes()},
		{name: "time of the next refresh by entries, other limits", variables: frequency("SCHEDULER_ENTRY_FREQUENCY_MIN_INTERVAL=30", "SCHEDULER_ENTRY_FREQUENCY_MAX_INTERVAL=300", "SCHEDULER_ENTRY_FREQUENCY_FACTOR=3"), prepared: prepared, exchanges: f.nextRefreshes()},
		{name: "time of the next refresh in New York", variables: environment("TZ=America/New_York", "SCHEDULER_ROUND_ROBIN_MIN_INTERVAL=1", "SCHEDULER_ROUND_ROBIN_MAX_INTERVAL=9999"), prepared: prepared, exchanges: f.refreshesWithTimeZones()},
		{name: "time of the next refresh in Istanbul", variables: environment("TZ=Europe/Istanbul", "SCHEDULER_ROUND_ROBIN_MIN_INTERVAL=1", "SCHEDULER_ROUND_ROBIN_MAX_INTERVAL=9999"), prepared: prepared, exchanges: f.refreshesWithTimeZones()},
		{name: "refreshes of feeds in parts", variables: environment("HTTP_CLIENT_MAX_BODY_SIZE=15"), prepared: prepared, exchanges: f.feedsInParts()},
		// Only Miniflux has the new entry after this.
		{name: "refresh with the status 205", variables: environment(), prepared: prepared, exchanges: []exchange{
			{name: "a feed", request: refresh(8301, ""), before: func() { f.told.Store(&told{status: http.StatusResetContent, body: shortFeed}) }, differs: resetContent},
		}},
		{name: "refreshes without private networks", variables: environment("FETCHER_ALLOW_PRIVATE_NETWORKS=0"), prepared: prepared, exchanges: []exchange{
			{name: "this computer", request: refresh(8301, ""), allows: deadServer},
		}},
	}
}

func refresh(id int, query string) string {
	return send("PUT", fmt.Sprintf("/v1/feeds/%d/refresh%s", id, query), "", refresherKey)
}

// refreshing collects requests for refreshes, each with what the server of the feeds says to it.
type refreshing struct {
	server    *feedServer
	exchanges []exchange
}

func (r *refreshing) tell(answer *told) func() { return func() { r.server.told.Store(answer) } }

func (r *refreshing) add(name string, id int, answer *told) {
	r.exchanges = append(r.exchanges, exchange{name: name, request: refresh(id, ""), before: r.tell(answer)})
}

// change runs this query before the last request.
func (r *refreshing) change(query string) { r.exchanges[len(r.exchanges)-1].query = query }

func (r *refreshing) force() {
	last := &r.exchanges[len(r.exchanges)-1]
	last.request = strings.Replace(last.request, "/refresh ", "/refresh?force=true ", 1)
}

func (r *refreshing) allow(reason string) { r.exchanges[len(r.exchanges)-1].allows = reason }

func (f *feedServer) refreshesOfOneFeed() []exchange {
	r := &refreshing{server: f}
	plain := func(name, request string) { r.exchanges = append(r.exchanges, exchange{name: name, request: request}) }
	for _, path := range []string{"/v1/feeds/8301/refresh", "/v1/feeds/8301/refresh/", "/v1/feeds/0/refresh", "/v1/feeds/x/refresh", "/v1/feeds/-1/refresh", "/v1/feeds/99/refresh", "/v1/feeds/8303/refresh", "/v1/feeds/8301/refresh/more"} {
		if !strings.Contains(path, "8301/refresh") || strings.Count(path, "/") > 4 {
			plain("PUT "+path, send("PUT", path, "", refresherKey))
		}
		for _, method := range []string{"GET", "POST", "DELETE", "PATCH", "OPTIONS"} {
			plain(method+" "+path, bare(method, path, refresherKey))
		}
	}
	plain("no login", send("PUT", "/v1/feeds/8301/refresh", ""))

	first := rss("<language>de</language>", item("1", "One", oldDate, "first", "/a.mp3", "/b.mp3"), item("2", "Two", oldDate, "second", "/c.mp3"), item("3", "Three", oldDate, "third"))
	cached := func(etag, date string) map[string]string {
		out := map[string]string{}
		if etag != "" {
			out["ETag"] = etag
		}
		if date != "" {
			out["Last-Modified"] = date
		}
		return out
	}
	later := "Sun, 03 Jan 2021 03:04:05 GMT"
	r.add("the first time", 8301, &told{headers: cached(`"1"`, oldDate), body: first, isStrict: true})
	plain("the feed after that", get("/v1/feeds/8305", refresherKey))
	r.add("nothing has changed", 8301, &told{headers: cached(`"1"`, oldDate), body: "never read", isStrict: true})
	r.add("nothing has changed since another date", 8301, &told{headers: cached(`"1"`, later), body: "never read", isStrict: true})
	r.add("nothing has changed, and nothing more", 8301, &told{status: http.StatusNotModified})
	r.add("the same ETag with another content", 8301, &told{headers: cached(`"1"`, oldDate), body: rss("", item("9", "Nobody sees this", oldDate, ""))})
	r.add("the same date with another content", 8301, &told{headers: cached("", oldDate), body: rss("", item("9", "Nobody sees this", oldDate, ""))})
	changed := rss("<language>en-GB</language><ttl>90</ttl>",
		item("1", "One &amp; more", later, "&lt;p onclick=&quot;bad()&quot;&gt;first again&lt;/p&gt;&lt;script&gt;bad()&lt;/script&gt;", "/b.mp3", "/d.mp3"), item("2", "Two", oldDate, "second again"), item("4", "Four", later, "fourth"), item("4", "Four again", later, "the same name"))
	r.add("another content", 8301, &told{headers: cached(`"2"`, oldDate), body: changed, isStrict: true})
	r.change("UPDATE entries SET status = 'read', starred = true, share_code = 'code', changed_at = '2025-07-02' WHERE feed_id = 8301 AND title = 'One'; UPDATE entries SET status = 'removed' WHERE feed_id = 8301 AND title = 'Two'; UPDATE enclosures SET media_progression = 7")
	r.add("no ETag and no date any more", 8301, &told{body: changed})
	r.add("a known entry was deleted", 8301, &told{body: changed})
	r.change("DELETE FROM entries WHERE feed_id = 8301 AND title LIKE 'Four%'")

	another := func(word string) string {
		return rss("", item("1", "One "+word, oldDate, "first "+word, "/"+word+".mp3"), item("new-"+word, "New "+word, oldDate, "new "+word))
	}
	for _, column := range []string{"ignore_entry_updates", "crawler", "ignore_http_cache", "disabled", "no_media_player", "hide_globally"} {
		// The crawler would ask for the pages of the entries, and is not written yet.
		content := another(column)
		if column == "crawler" {
			content = rss("", item("1", "One crawled", oldDate, "first crawled", "/crawled.mp3"))
		}
		r.add("a feed with "+column, 8301, &told{headers: cached(`"`+column+`"`, ""), body: content, isStrict: true})
		r.change("UPDATE feeds SET " + column + " = true WHERE id = 8301")
		r.add("the same again with "+column, 8301, &told{headers: cached(`"`+column+`"`, ""), body: another(column + "-again"), isStrict: true})
		if column != "crawler" {
			r.add("the same again with "+column+", forced", 8301, &told{headers: cached(`"`+column+`"`, ""), body: another(column + "-forced"), isStrict: true})
			r.force()
		}
		r.add("after "+column, 8301, &told{body: rss("", item("1", "One after "+column, oldDate, "first"))})
		r.change("UPDATE feeds SET " + column + " = false WHERE id = 8301")
	}
	for at, query := range []string{"?force=1", "?force=0", "?force=false", "?force=yes", "?force", "?force=t&force=f", "?FORCE=1", "?force=TRUE"} {
		r.exchanges = append(r.exchanges, exchange{
			name: "asked with " + query, request: refresh(8301, query), before: r.tell(&told{headers: cached(`"query"`, ""), body: rss("", item("1", fmt.Sprintf("One for question %d", at), oldDate, "")), isStrict: true}),
		})
	}

	for name, rules := range map[string]string{
		"blocklist_rules": "(?i)two", "keeplist_rules": "(?i)two", "block_filter_entry_rules": "EntryTitle=Two", "keep_filter_entry_rules": "EntryTitle=Two", "rewrite_rules": `add_dynamic_image, replace("second"|"2nd")`, "url_rewrite_rules": `rewrite("/([0-9])$"|"/rewritten/$1")`,
	} {
		r.add("a feed with "+name, 8301, &told{body: rss("", item("rules-1-"+name, "One", oldDate, "first"), item("rules-2-"+name, "Two", oldDate, "second"))})
		r.change("UPDATE feeds SET blocklist_rules = '', keeplist_rules = '', block_filter_entry_rules = '', keep_filter_entry_rules = '', rewrite_rules = '', url_rewrite_rules = '' WHERE id = 8301; UPDATE feeds SET " + name + " = '" + rules + "' WHERE id = 8301")
	}
	// A map has no order, but the numbers of the entries need one.
	rules := r.exchanges[len(r.exchanges)-6:]
	slices.SortFunc(rules, func(a, b exchange) int { return strings.Compare(a.name, b.name) })

	r.add("a feed without the address of its site", 8302, &told{body: rss("", item("1", "One", oldDate, "<a href=\"2\">two</a>"))})
	r.add("a feed whose server has changed the addresses", 8302, &told{body: strings.Replace(rss("", item("1", "One", oldDate, "")), "https://new-site.example/", "https://third-site.example/", 1)})
	r.add("everything that an entry can have", 8302, &told{body: fullFeed()})
	r.add("everything again", 8302, &told{body: fullFeed()})
	r.add("no entries", 8302, &told{body: rss("")})
	r.add("the content of somebody else with the same names", 8305, &told{body: first})
	to := func(target string) *told {
		return &told{status: http.StatusFound, headers: map[string]string{"Location": target}}
	}
	r.add("a redirect to a new address", 8305, to(f.at("/short-feed")))
	r.add("a redirect to the address of another feed", 8305, to(f.at("/new/told/1")))
	r.add("a redirect to itself", 8305, to("?"))
	r.add("a redirect to the address of somebody else", 8305, to(f.at("/new/echo?somebody")))
	r.change("UPDATE feeds SET feed_url = '" + f.at("/new/echo?somebody") + "' WHERE id = 8303")
	r.add("with secrets", 8305, &told{})
	r.change("UPDATE feeds SET feed_url = '" + f.at("/new/echo?secrets") + "', username = 'ada', password = '" + feedPassword + "', cookie = 'session=1', user_agent = 'my reader', etag_header = '\"1\"', last_modified_header = '" + oldDate + "' WHERE id = 8305")
	return r.exchanges
}

func (f *feedServer) failedRefreshes() []exchange {
	r := &refreshing{server: f}
	good := &told{body: rss("", item("1", "One", oldDate, "first"))}
	senders := []struct {
		id  int
		key string
	}{{8301, refresherKey}, {8303, germanKey}, {8304, otherLanguageKey}}
	for _, status := range []int{400, 401, 403, 404, 405, 410, 418, 429, 500, 501, 502, 503, 504, 599, 204, 203} {
		for _, sender := range senders {
			r.add(fmt.Sprintf("status %d for feed %d", status, sender.id), sender.id, &told{status: status, body: good.body})
			last := &r.exchanges[len(r.exchanges)-1]
			last.request = strings.Replace(last.request, refresherKey, sender.key, 1)
		}
	}
	// The count of the second one has no room for more.
	r.add("it works again", 8301, good)
	r.add("a challenge", 8301, &told{status: http.StatusForbidden, headers: map[string]string{"Cf-Mitigated": "challenge", "Content-Type": "text/html"}})
	r.add("an empty answer", 8301, &told{headers: map[string]string{"Content-Length": "0"}})
	r.add("an empty answer with two zeros", 8301, &told{headers: map[string]string{"Content-Length": "00"}})
	r.add("the ETag stays after a failure", 8301, &told{headers: map[string]string{"ETag": `"bad"`}, body: "<rss>"})
	r.allow(brokenFeed)
	r.add("too much", 8301, &told{body: shortFeed + strings.Repeat(" ", largestFeed)})
	at := func(name, address, reason string) {
		r.add(name, 8301, good)
		r.change("UPDATE feeds SET feed_url = '" + strings.ReplaceAll(address, "'", "''") + "' WHERE id = 8301")
		r.allow(reason)
	}
	for _, text := range []string{"no feed", "<html><body>no feed</body></html>", "  ", "<rss>", "<feed>", "{", "<rss><channel></channel></rss>", "<feed version=\"0.3\"><title>T</feed>"} {
		at(fmt.Sprintf("the text %q", text), f.at("/new/text/"+url.PathEscape(text)), brokenFeed)
	}
	for _, path := range []string{"/gzip", "/brotli", "/empty", "/gzip-bomb", "/new/flood", "/redirect-nowhere", "/redirects/9"} {
		at(path, f.at(path), "")
	}
	for _, path := range []string{"/gzip-broken", "/brotli-broken", "/plain-as-gzip", "/cut-off", "/new/endless"} {
		at(path, f.at(path), brokenBody)
	}
	for _, path := range []string{"/redirects/10", "/redirect-loop", "/hang-up", "/new/silent"} {
		at(path, f.at(path), deadServer)
	}
	for way, name := range []string{"at once", "after the request", "in a record", "by a reset"} {
		for _, scheme := range []string{"http", "https"} {
			if scheme == "http" && way == dropInRecord {
				continue
			}
			reason := deadServer
			if way == dropInRecord {
				reason = cutAnswer
			}
			at(scheme+", the connection ends "+name, scheme+"://"+f.dropping.Addr().String()+"/", reason)
			r.exchanges[len(r.exchanges)-1].before = func() { f.drop.Store(int64(way)) }
		}
	}
	at("nobody there", "http://127.0.0.1:1/", deadServer)
	at("no address", "feed", deadServer)
	at("another server", "https://feeds.example/", needsProxy)
	at("a feed again", f.at("/short-feed"), "")
	for _, header := range []string{"ETag=%22%FF%22", "Last-Modified=caf%E9"} {
		at("cached with "+header, f.at("/new/cached?"+header), serverError)
	}
	at("a feed again after that", f.at("/short-feed"), "")
	at("half of an answer", f.at("/new/half"), cutAnswer)
	r.add("the count of failures has no room for more", 8303, &told{status: http.StatusNotFound})
	r.change("UPDATE feeds SET parsing_error_count = 2147483647 WHERE id = 8303")
	last := &r.exchanges[len(r.exchanges)-1]
	last.request, last.differs = strings.Replace(last.request, refresherKey, germanKey, 1), lostFailure
	return r.exchanges
}

// feedsInParts adds a feed of each format that our program does not keep in the memory as a whole, and then brings all its
// entries up to date.
func (f *feedServer) feedsInParts() []exchange {
	r := &refreshing{server: f}
	for at, format := range formats {
		r.exchanges = append(r.exchanges, exchange{
			name: "a new feed in " + format, request: send("POST", "/v1/feeds", `{"feed_url":`+inJSON(f.at(fmt.Sprintf("/new/told/parts%d", at)))+`}`, refresherKey),
			before: r.tell(&told{headers: map[string]string{"ETag": `"1"`}, body: string(feedInParts(format, "first"))}),
		})
		// One such feed in the database is enough.
		r.change("DELETE FROM feeds WHERE id > 9000")
		r.add("another content in "+format, 9001+at, &told{headers: map[string]string{"ETag": `"2"`}, body: string(feedInParts(format, "second")), isStrict: true})
	}
	return r.exchanges
}

// refreshedSamples gives one feed the content of all samples and of damaged copies of them, one after the other.
func (f *feedServer) refreshedSamples() []exchange {
	r := &refreshing{server: f}
	for _, name := range f.names {
		r.add(name, 8301, &told{})
		r.change("UPDATE feeds SET feed_url = '" + strings.ReplaceAll(f.at("/feeds/"+url.PathEscape(name)), "'", "''") + "' WHERE id = 8301")
		r.allow(brokenFeed)
	}
	return r.exchanges
}

func (f *feedServer) nextRefreshes() []exchange {
	r := &refreshing{server: f}
	hour := 3600
	for _, status := range []int{http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		for _, value := range []string{"", "0", "1", "1800", "7200", "36000", "999999", "-7200", "99999999999", "99999999999999999999", "2h", "7200.5", " 7200 "} {
			r.add(fmt.Sprintf("status %d and a pause of %q", status, value), 8301, &told{status: status, headers: map[string]string{"Retry-After": value}})
		}
		for _, seconds := range []int{-hour, 5 * hour, 200 * hour} {
			r.add(fmt.Sprintf("status %d and a pause until %d seconds from now", status, seconds), 8301, &told{status: status, after: map[string]int{"Retry-After": seconds}})
		}
	}
	for _, value := range []string{"max-age=0", "max-age=600", "max-age=10800", "public, max-age=10800", "max-age=99999999", "MAX-AGE=10800", "max-age=x", "s-maxage=10800", `max-age="10800"`, "max-age=-10800", "no-store", "max-age=7200,max-age=10800", "max-age=99999999999999999999"} {
		r.add("Cache-Control: "+value, 8301, &told{headers: map[string]string{"Cache-Control": value}, body: rss("")})
	}
	for _, value := range []string{"0", "", "soon", "Sunday, 06-Nov-94 08:49:37 GMT", "Sun Nov  6 08:49:37 1994"} {
		r.add("Expires: "+value, 8301, &told{headers: map[string]string{"Expires": value}, body: rss("")})
	}
	for _, seconds := range []int{-hour, 600, 4*hour + 30, 200 * hour} {
		r.add(fmt.Sprintf("Expires %d seconds from now", seconds), 8301, &told{after: map[string]int{"Expires": seconds}, body: rss("")})
	}
	for _, minutes := range []string{"0", "10", "61", "240", "9999", "-240", "x", " 240 ", "1.5", "99999999999999999999", "9223372036854775807", "153722867280913"} {
		r.add("a ttl of "+minutes, 8301, &told{body: rss("<ttl>" + minutes + "</ttl>")})
	}
	r.add("the longest time counts", 8301, &told{headers: map[string]string{"Cache-Control": "max-age=10800"}, after: map[string]int{"Expires": 4*hour + 30}, body: rss("<ttl>200</ttl>")})
	r.add("nothing has changed, but it stays new for long", 8301, &told{status: http.StatusNotModified, headers: map[string]string{"Cache-Control": "max-age=10800"}})
	r.add("a failure, but it stays new for long", 8301, &told{status: http.StatusNotFound, headers: map[string]string{"Cache-Control": "max-age=10800"}})
	// The entries of the last week say how often there is a new one.
	for _, count := range []int{1, 2, 3, 30, 300} {
		r.add(fmt.Sprintf("%d entries in six days", count), 8301, &told{body: rss("")})
		r.change(fmt.Sprintf(`DELETE FROM entries WHERE feed_id = 8301; INSERT INTO entries (user_id, feed_id, hash, title, url, changed_at, published_at)
			SELECT 1301, 8301, number, '', '', now(), date_trunc('day', now()) - interval '6 days' * number / greatest(%[1]d - 1, 1) FROM generate_series(0, %[1]d - 1) number`, count))
		r.add(fmt.Sprintf("%d entries in six days, and a ttl", count), 8301, &told{body: rss("<ttl>200</ttl>")})
	}
	r.add("entries at the same time", 8301, &told{body: rss("")})
	r.change("UPDATE entries SET published_at = now()")
	return r.exchanges
}

// refreshesWithTimeZones has dates with the names that the time zones of the settings have for their times, and with others.
func (f *feedServer) refreshesWithTimeZones() []exchange {
	r := &refreshing{server: f}
	// A time in Expires counts in whole minutes, so it has half a minute more. The pause is rounded, and so has none.
	const day, pause = 24*3600 + 30, 24 * 3600
	for _, zone := range []string{"GMT", "UTC", "EST", "EDT", "EWT", "LMT", "EET", "EEST", "+03", "+04", "+3", "-05", "PST", "GMT+3", "GMT-10", "GMT+", "GMT+24", "est", "EXAMPLE"} {
		r.add("Expires in "+zone, 8301, &told{after: map[string]int{"Expires": day}, zone: zone, body: rss("")})
		r.add("a pause until a time in "+zone, 8301, &told{status: http.StatusTooManyRequests, after: map[string]int{"Retry-After": pause}, zone: zone})
	}
	return r.exchanges
}

// differInError returns whether two rows are the same feed, and only differ after the mark in the text about its failure.
func differInError(mark string) func(expected, actual string) bool {
	return func(expected, actual string) bool {
		var theirs, ours map[string]any
		if json.Unmarshal([]byte(expected), &theirs) != nil || json.Unmarshal([]byte(actual), &ours) != nil {
			return false
		}
		theirText, _ := theirs["parsing_error_msg"].(string)
		ourText, _ := ours["parsing_error_msg"].(string)
		before, _, isMarked := strings.Cut(theirText, mark)
		theirs["parsing_error_msg"] = ourText
		return isMarked && strings.HasPrefix(ourText, before+mark) && maps.EqualFunc(theirs, ours, func(a, b any) bool { return fmt.Sprint(a) == fmt.Sprint(b) })
	}
}

// checkRefreshes looks at what cannot be seen in one answer of our program.
func checkRefreshes(s *side, feeds *feedServer) error {
	for _, query := range feeds.preparedRefreshes() {
		if _, err := s.store.Exec(query); err != nil {
			return err
		}
	}
	for _, check := range []func(*side, *feedServer) error{checkRefreshesAtOnce, checkChangesMeanwhile, checkOthersMeanwhile, checkHiddenPasswordsOfRefreshes, checkRefreshWithoutPrivateNetworks, checkContentStays} {
		if err := check(s, feeds); err != nil {
			return err
		}
	}
	return nil
}

// checkRefreshesAtOnce asks for the same feed many times at once. Its server only gets one request at a time.
func checkRefreshesAtOnce(s *side, feeds *feedServer) error {
	if err := s.start([]string{"FETCHER_ALLOW_PRIVATE_NETWORKS=1"}); err != nil {
		return err
	}
	slow := &told{wait: pause, body: shortFeed}
	feeds.told.Store(slow)
	const each = 4
	type outcome struct {
		answer
		err error
	}
	outcomes := make(chan outcome, each)
	for range each {
		go func() {
			answer, err := s.ask("PUT", refresh(8301, "?force=true"))
			outcomes <- outcome{answer, err}
		}()
	}
	for range each {
		if found := <-outcomes; found.err != nil || found.status != http.StatusNoContent {
			return fmt.Errorf("%s answers with %d %q to one of many refreshes: %w", s.name, found.status, found.body, found.err)
		}
	}
	if most := slow.most.Load(); most != 1 {
		return fmt.Errorf("%s asks for the same feed %d times at once", s.name, most)
	}
	return s.stop()
}

// checkContentStays lets new entries of a feed use up what our program has for the content of all of them. The entry that
// was there before gets its new title, and keeps its content with the reading time.
func checkContentStays(s *side, feeds *feedServer) error {
	if _, err := s.store.Exec("INSERT INTO feeds (id, user_id, category_id, title, feed_url, site_url) VALUES (8320, 1301, 7301, '', $1, '')", feeds.at("/new/told/long")); err != nil {
		return err
	}
	if err := s.start([]string{"FETCHER_ALLOW_PRIVATE_NETWORKS=1"}); err != nil {
		return err
	}
	document := func(title string, others int) *told {
		// The newest entry comes first, and our program works on the oldest one first.
		out := "<rss><channel><link>https://site.example/</link><item><guid>old</guid><title>" + title + "</title><description>" + strings.Repeat("some words ", 600) + "</description></item>"
		for number := range others {
			out += fmt.Sprintf("<item><guid>%d</guid><link>https://site.example/%s/</link><description>%s</description></item>", number, strings.Repeat("a", 1500), strings.Repeat("&lt;a href=&quot;b&quot;&gt;", 6000))
		}
		return &told{body: out + "</channel></rss>"}
	}
	for _, change := range []struct {
		title, query string
		others       int
	}{{"first", "", 0}, {"second", "", 8}, {"third", "?force=true", 8}} {
		feeds.told.Store(document(change.title, change.others))
		answer, err := s.ask("PUT", refresh(8320, change.query))
		if err != nil || answer.status != http.StatusNoContent {
			return fmt.Errorf("%s answers with %d to a refresh with long entries: %w", s.name, answer.status, err)
		}
		var found string
		if err := s.store.QueryRow(`SELECT concat_ws(' ', title, length(content), reading_time, document_vectors @@ 'word | words', (SELECT count(*) > 0 FROM entries WHERE feed_id = 8320 AND content = '' AND url LIKE '%/aaa%')) FROM entries WHERE feed_id = 8320 AND title = $1`, change.title).Scan(&found); err != nil {
			return err
		}
		if expected := fmt.Sprintf("%s 6600 5 t %.1s", change.title, strconv.FormatBool(change.others > 0)); found != expected {
			return fmt.Errorf("%s has %q of an entry after the refresh %q, and not %q", s.name, found, change.title, expected)
		}
	}
	return s.stop()
}

// checkChangesMeanwhile changes and removes feeds while their server is asked, and ends the program then.
func checkChangesMeanwhile(s *side, feeds *feedServer) error {
	if err := s.start([]string{"FETCHER_ALLOW_PRIVATE_NETWORKS=1"}); err != nil {
		return err
	}
	type outcome struct {
		answer
		err error
	}
	// meanwhile asks for the feed, does something while the server is slow, and returns the status.
	meanwhile := func(id int, do func() error) (int, error) {
		slow := &told{wait: 3 * pause, headers: map[string]string{"ETag": `"new"`}, body: shortFeed}
		feeds.told.Store(slow)
		done := make(chan outcome, 1)
		go func() {
			answer, err := s.ask("PUT", refresh(id, ""))
			done <- outcome{answer, err}
		}()
		for deadline := time.Now().Add(patience); slow.waiting.Load() == 0; time.Sleep(time.Millisecond) {
			if len(done) > 0 || time.Now().After(deadline) {
				return 0, fmt.Errorf("%s does not ask the server of feed %d", s.name, id)
			}
		}
		err := do()
		// A program that ends gives its answers first.
		if err == nil && s.command != nil && slow.waiting.Load() == 0 {
			err = errors.New("this took longer than the answer of the server")
		}
		found := <-done
		return found.status, errors.Join(err, found.err)
	}
	change := func(id int, body string) func() error {
		return func() error {
			answer, err := s.ask("PUT", send("PUT", fmt.Sprintf("/v1/feeds/%d", id), body, refresherKey))
			if err == nil && answer.status != http.StatusCreated {
				err = fmt.Errorf("%s cannot change a feed meanwhile: %d %q", s.name, answer.status, answer.body)
			}
			return err
		}
	}
	for _, one := range []struct {
		id       int
		name     string
		do       func() error
		status   int
		query    string
		expected string
	}{
		{8301, "gets another title", change(8301, `{"title":"another","crawler":true}`), http.StatusNoContent, `SELECT title || crawler || etag_header || (SELECT count(*) FROM entries WHERE feed_id = 8301) FROM feeds WHERE id = 8301`, `anothertrue"new"1`},
		{8302, "gets another address", change(8302, `{"feed_url":"https://moved.example/"}`), http.StatusNoContent, `SELECT feed_url || etag_header FROM feeds WHERE id = 8302`, "https://moved.example/"},
		{8305, "is removed", func() error {
			_, err := s.ask("DELETE", send("DELETE", "/v1/feeds/8305", "", refresherKey))
			return err
		}, http.StatusInternalServerError, `SELECT count(*) FROM entries WHERE feed_id = 8305`, "0"},
		{8301, "is asked for when the program ends", s.stop, http.StatusNoContent, `SELECT parsing_error_count FROM feeds WHERE id = 8301`, "0"},
	} {
		status, err := meanwhile(one.id, one.do)
		if err != nil {
			return fmt.Errorf("a feed %s: %w", one.name, err)
		}
		var found string
		if err := s.store.QueryRow(one.query).Scan(&found); err != nil {
			return err
		}
		if status != one.status || found != one.expected {
			return fmt.Errorf("%s answers with %d if a feed %s, and has %q", s.name, status, one.name, found)
		}
	}
	return nil
}

// checkOthersMeanwhile refreshes feeds of one user that take long to work on. Short requests and the refresh for somebody
// else get their answer meanwhile.
func checkOthersMeanwhile(s *side, feeds *feedServer) error {
	for _, change := range []struct {
		query     string
		arguments []any
	}{
		{"INSERT INTO feeds (id, user_id, category_id, title, feed_url, site_url, block_filter_entry_rules) SELECT 8310 + number, 1301, 7301, '', $1 || number, '', $2 FROM generate_series(1, 4) number", []any{feeds.at("/new/many?"), slowRules()}},
		{"UPDATE feeds SET feed_url = $1 WHERE id = 8303", []any{feeds.at("/short-feed")}},
	} {
		if _, err := s.store.Exec(change.query, change.arguments...); err != nil {
			return err
		}
	}
	if err := s.start([]string{"FETCHER_ALLOW_PRIVATE_NETWORKS=1", "DATABASE_MAX_CONNS=2"}); err != nil {
		return err
	}
	before := feeds.manyRead.Load()
	done := make(chan struct{}, 4)
	for number := range 4 {
		go func() {
			// The program is stopped before the answer comes.
			s.ask("PUT", refresh(8311+number, ""))
			done <- struct{}{}
		}()
	}
	for deadline := time.Now().Add(patience); feeds.manyRead.Load()-before < 4 && time.Now().Before(deadline); {
		time.Sleep(pause / 10)
	}
	time.Sleep(pause)
	var failure error
	for _, short := range []struct {
		method, request string
		status          int
	}{
		{"GET", get("/v1/me", refresherKey), http.StatusOK},
		{"GET", get("/v1/feeds/8301", refresherKey), http.StatusOK},
		{"PUT", send("PUT", "/v1/feeds/8303/refresh", "", germanKey), http.StatusNoContent},
	} {
		started := time.Now()
		answer, err := s.ask(short.method, short.request)
		if err != nil || answer.status != short.status || time.Since(started) > slowAnswer {
			failure = fmt.Errorf("%s answers with %d after %s while it works on feeds: %.40q: %w", s.name, answer.status, time.Since(started), short.request, err)
			break
		}
	}
	early := len(done)
	s.kill()
	for range 4 {
		<-done
	}
	if failure == nil && early > 0 {
		failure = fmt.Errorf("%s has no long work on %d of 4 feeds", s.name, early)
	}
	return failure
}

// checkHiddenPasswordsOfRefreshes lets refreshes fail in many ways. Neither the answer nor the text in the feed nor the log
// may have a password.
func checkHiddenPasswordsOfRefreshes(s *side, feeds *feedServer) error {
	for _, variables := range [][]string{{}, {"HTTP_CLIENT_PROXY=http://ada:hidden@127.0.0.1:1"}, {"HTTP_CLIENT_PROXIES=http://ada:hidden@127.0.0.1:1"}, {"FETCHER_ALLOW_PRIVATE_NETWORKS=0"}} {
		if err := s.start(append([]string{"LOG_LEVEL=debug", "HTTP_CLIENT_TIMEOUT=1", "FETCHER_ALLOW_PRIVATE_NETWORKS=1", "FETCHER_ALLOW_PRIVATE_FEED_PROXY=1"}, variables...)); err != nil {
			return err
		}
		addresses := []string{malformedAddress, feeds.at("/new/go-to-malformed"), "http://ada:hidden@127.0.0.1:1/?token=hidden", feeds.at("/new/go-with-password/short-feed")}
		for _, path := range []string{"/new/status/404", "/new/status/429", "/new/text/no%20feed", "/new/text/%3Crss%3E", "/empty", "/hang-up", "/new/silent", "/gzip-broken", "/short-feed", "/new/cached?ETag=%FF"} {
			addresses = append(addresses, strings.Replace(feeds.at(path), "//", "//ada:hidden@", 1))
			if !strings.Contains(path, "?") {
				addresses = append(addresses, feeds.at("/new/go-with-password"+path))
			}
		}
		for _, more := range []string{"", ", fetch_via_proxy = true", ", proxy_url = 'http://ada:hidden@127.0.0.1:1', fetch_via_proxy = false"} {
			for number, address := range addresses {
				if _, err := s.store.Exec("UPDATE feeds SET username = 'eve', password = 'hidden', cookie = 'hidden', etag_header = '', feed_url = $1"+more+" WHERE id = 8301", address); err != nil {
					return err
				}
				answer, err := s.ask("PUT", refresh(8301, ""))
				if err != nil {
					return err
				}
				var text string
				if err := s.store.QueryRow("SELECT parsing_error_msg FROM feeds WHERE id = 8301").Scan(&text); err != nil {
					return err
				}
				if strings.Contains(answer.body+text, "hidden") || (answer.status >= 400) != (text != "") {
					return fmt.Errorf("%s answers with %d %q to a refresh of address %d, and the feed has %q", s.name, answer.status, answer.body, number, text)
				}
			}
		}
		if err := s.stop(); err != nil {
			return err
		}
		lines := s.lines()
		for _, line := range lines {
			if strings.Contains(line, "hidden") {
				return fmt.Errorf("%s writes a password to its log: %q", s.name, line)
			}
		}
		if len(lines) == 0 {
			return fmt.Errorf("%s writes no log", s.name)
		}
	}
	return nil
}

// checkRefreshWithoutPrivateNetworks makes sure that our program does not connect to this computer if it may not, also
// if the feed was added when it was allowed.
func checkRefreshWithoutPrivateNetworks(s *side, feeds *feedServer) error {
	if err := s.start([]string{"FETCHER_ALLOW_PRIVATE_NETWORKS=0"}); err != nil {
		return err
	}
	before := feeds.connections.Load()
	for _, address := range []string{feeds.at("/short-feed"), feeds.other("/short-feed"), feeds.secure.URL + "/short-feed"} {
		if _, err := s.store.Exec("UPDATE feeds SET proxy_url = '', fetch_via_proxy = false, feed_url = $1 WHERE id = 8301", address); err != nil {
			return err
		}
		answer, err := s.ask("PUT", refresh(8301, "?force=true"))
		if err != nil {
			return err
		}
		if answer.status != http.StatusInternalServerError || !strings.Contains(answer.body, "refusing to access private network host") {
			return fmt.Errorf("%s answers with %d %q to a refresh of %s", s.name, answer.status, answer.body, address)
		}
	}
	if count := feeds.connections.Load() - before; count > 0 {
		return fmt.Errorf("%s connects to this computer %d times", s.name, count)
	}
	return s.stop()
}

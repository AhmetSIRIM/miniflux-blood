package main

import (
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
)

// The owner has most of the categories, the other user has some with the same titles, and the last one has a single one.
const ownerKey, otherKey, lastKey = "X-Auth-Token: key of the owner", "X-Auth-Token: key of the other", "X-Auth-Token: key of the last"

// preparedCategories have their own numbers, so that requests can name them. New ones start with 5001.
var preparedCategories = []string{
	"INSERT INTO users (id, username, password) VALUES (1001, 'owner', ''), (1002, 'other', ''), (1003, 'last', '')",
	"INSERT INTO api_keys (user_id, token_hash, description) VALUES (1001, sha256('key of the owner'), ''), (1002, sha256('key of the other'), ''), (1003, sha256('key of the last'), '')",
	`INSERT INTO categories (id, user_id, title, hide_globally) VALUES (2001, 1001, 'News', false), (2002, 1001, 'empty', true), (2003, 1001, 'Blogs', false), (2004, 1001, 'some', false),
		(2011, 1002, 'News', false), (2012, 1002, 'theirs', true), (2021, 1003, 'All', false)`,
	// Their order depends on the collation of the database.
	`INSERT INTO categories (id, user_id, title) SELECT 2100 + number, 1001, title
		FROM unnest(ARRAY['a', 'B', 'b', 'Á', 'ä', 'z', 'Z', '_x', '-x', '10', '9', ' space', 'İ', 'i', 'I', 'ı', 'ß', 'ẞ', 'ss', 'É', 'é', 'e', '<b>&', '日本', '👋', '"']) WITH ORDINALITY t (title, number)`,
	"SELECT setval('categories_id_seq', 5000)",
	// The last feed is one of the other user in a category of the owner, which only a change of the tables by hand can make.
	`INSERT INTO feeds (id, user_id, category_id, title, feed_url, site_url, checked_at) SELECT 3000 + number, user_id, category_id, 'feed ' || number, 'https://example.org/' || number, 'https://example.org/', '2025-01-02'
		FROM (VALUES (1, 1001, 2001), (2, 1001, 2001), (3, 1001, 2003), (4, 1002, 2011), (5, 1003, 2021), (6, 1001, 2004), (7, 1002, 2001)) v (number, user_id, category_id)`,
	// The time of a program in another time zone is wrong by hours, and not by days.
	`INSERT INTO entries (user_id, feed_id, hash, published_at, title, url, status, changed_at, created_at)
		SELECT user_id, feeds.id, name, at, name, 'https://example.org/' || name, status::entry_status, '2025-01-02', '2025-01-02'
		FROM feeds, (VALUES ('old', '2025-01-02', 'unread'), ('known', '2025-01-02', 'read'), ('last hour', now() - interval '1 hour', 'unread'), ('next hour', now() + interval '1 hour', 'unread'), ('far', '2099-01-01', 'unread')) e (name, at, status)
		WHERE feeds.id > 3000 AND (name = 'old' OR feeds.id <> 3006)`,
}

// changesOfCategories returns requests that depend on what the ones before them did.
func changesOfCategories() []exchange {
	var out []exchange
	add := func(name, request string) { out = append(out, exchange{name: name, request: request}) }
	odd := func(name, request, why string) {
		out = append(out, exchange{name: name, request: request, differs: why})
	}
	admin := "X-Auth-Token: " + apiKey
	// For the others, a category of the owner has to look like none, also for an administrator.
	each := func(name string, request func(key string) string, why string) {
		for _, sender := range [][2]string{{"administrator", admin}, {"the other user", otherKey}, {"the owner", ownerKey}} {
			odd(name+" as "+sender[0], request(sender[1]), why)
		}
	}
	lists := func(when string) {
		for _, sender := range [][2]string{{"the owner", ownerKey}, {"the other user", otherKey}, {"the last user", lastKey}} {
			add(fmt.Sprintf("categories of %s %s", sender[0], when), get("/v1/categories", sender[1]))
			add(fmt.Sprintf("counts of %s %s", sender[0], when), get("/v1/categories?counts=true", sender[1]))
		}
	}

	for _, path := range []string{"/v1/categories", "/v1/categories/", "/v1/categories/2001", "/v1/categories/2001/", "/v1/categories/2001/mark-all-as-read", "/v1/categories/2001/mark-all-as-read/", "/v1/categories/2001/other", "/v1/categories//mark-all-as-read"} {
		for _, method := range []string{"GET", "HEAD", "POST", "PATCH", "OPTIONS", "TRACE"} {
			why := ""
			if method == "HEAD" && strings.Contains(path, "//") {
				why = redirected
			}
			odd(method+" "+path, bare(method, path, ownerKey), why)
		}
	}
	for _, request := range [][2]string{{"GET", "/v1/categories"}, {"POST", "/v1/categories"}, {"PUT", "/v1/categories/2001"}, {"DELETE", "/v1/categories/2001"}, {"PUT", "/v1/categories/2001/mark-all-as-read"}} {
		add(request[0]+" "+request[1]+" without a login", bare(request[0], request[1]))
		add(request[0]+" "+request[1]+" with a wrong key", send(request[0], request[1], `{"title":"x"}`, "X-Auth-Token: wrong"))
	}

	lists("at the start")
	for _, query := range []string{"counts=1", "counts=t", "counts=T", "counts=TRUE", "counts=True", "counts=tRUE", "counts=0", "counts=false", "counts=yes", "counts=", "counts", "Counts=true", "counts=true&counts=false", "counts=&counts=true", "a=b&c%6Funts=%74rue", "counts=true;", "a;b&counts=true", "counts=+true", "counts=true+", "counts=%00", "", "&&counts=true&", "counts==true"} {
		add("categories?"+query, get("/v1/categories?"+query, ownerKey))
	}
	for _, count := range []int{9_999, 10_000} {
		add(fmt.Sprintf("counts after %d parameters", count), get("/v1/categories?"+strings.Repeat("a&", count)+"counts=true", ownerKey))
	}
	add("counts, packed", get("/v1/categories?counts=true", ownerKey, "Accept-Encoding: gzip"))
	add("order by title", send("PUT", "/v1/users/1001", `{"categories_sorting_order":"alphabetical"}`, ownerKey))
	lists("in the order of the titles")
	add("order by unread entries", send("PUT", "/v1/users/1001", `{"categories_sorting_order":"unread_count"}`, ownerKey))

	// Some of these have another lower case in Go than in the database, or none there. Which ones depends on its system.
	for _, title := range []string{"Weather", "Weather", "WEATHER", "weather ", "news", "NEWS", "theirs", "ÉTÉ", "été", "E\u0301TE\u0301", "İ", "i\u0307", "Σ", "ς", "σ", "STRASSE", "straße", "STRAẞE", "\u212a", "k", "ǅ", "ǆ", "Ǆ", "Ⅷ", "ⅷ", "\u1e9e", "\U00010400", "\U00010428", "ჩ", "Ჩ", "Ꭰ", "ꭰ", "\u01c5", "\ua7cb", "\ua7cb", "\u038f", "\u038f", "\u03ce", " ", "\u00a0", "a\tb"} {
		add(fmt.Sprintf("new category %+q", title), send("POST", "/v1/categories", fmt.Sprintf(`{"title":%q}`, title), ownerKey))
	}
	add("a title of somebody else", send("POST", "/v1/categories", `{"title":"WEATHER"}`, otherKey))
	for _, body := range []string{
		`{}`, `null`, `[]`, `"a"`, `1`, ``, `{`, `{"title":""}`, `{"title":null}`, `{"title":"a null","hide_globally":null}`, `{"title":"hidden","hide_globally":true}`, `{"title":"not hidden","hide_globally":false}`, `{"hide_globally":true}`,
		`{"title":1}`, `{"title":["a"]}`, `{"title":"x","hide_globally":"true"}`, `{"title":"x","hide_globally":1}`, `{"title":"x","hide_globally":{}}`, `{"title":"first","title":"last"}`, `{"title":"kept","title":null}`, `{"TITLE":"case","Hide_Globally":true}`,
		`{"title":"<b>\u2028&\" \\"}`, `{"title":"lone \ud800"}`, "{\"title\":\"bytes \xff\"}", `{"title":"more"} x`, `{"title":"bad",}`, `{"title":"ids","id":1,"user_id":1002}`, `{"title":"` + strings.Repeat("long ", 500) + `"}`,
	} {
		add(fmt.Sprintf("new category with %.60q", body), send("POST", "/v1/categories", body, ownerKey))
	}
	odd("new category with a zero", send("POST", "/v1/categories", `{"title":"a \"zero\u0000\" \u200b\\ é"}`, ownerKey), serverError)
	// PostgreSQL has no room for such a title in the index, because it cannot pack it.
	var long strings.Builder
	for number := range 3000 {
		long.WriteRune(rune(0x4e00 + number*7919%20000))
	}
	odd("new category with a title that is too long", send("POST", "/v1/categories", `{"title":"`+long.String()+`"}`, ownerKey), longTitle)
	for _, kind := range []string{"", "text/plain"} {
		add("new category with type "+kind, sendAs(kind, "POST", "/v1/categories", `{"title":"type"}`, ownerKey))
		for _, id := range []string{"2001", "99", "0"} {
			each("change of "+id+" with type "+kind, func(key string) string { return sendAs(kind, "PUT", "/v1/categories/"+id, `{"title":"type"}`, key) }, "")
		}
	}
	lists("with the new ones")

	for _, id := range []string{"2001", "+2001", "02001", "2011", "0", "-5", "99", "x", "%32001", "9223372036854775808"} {
		for _, body := range []string{`{}`, `{`, `{"title":"changed"}`, `{"title":"CHANGED","hide_globally":true}`} {
			each("change of "+id+" with "+body, func(key string) string { return send("PUT", "/v1/categories/"+id, body, key) }, "")
		}
	}
	each("change of a number that is too large", func(key string) string { return send("PUT", "/v1/categories/9223372036854775807", "{}", key) }, wideNumber)
	for _, body := range []string{
		`{"title":"News"}`, `{"title":"NEWS"}`, `{"title":"NEWS"}`, `{"title":"blogs"}`, `{"title":"Blogs"}`, `{"title":"É"}`, `{"title":"İ"}`, `{"title":""}`, `{"title":null}`, `{"title":" "}`, `{"title":"","hide_globally":true}`, `{"hide_globally":true}`, `{"hide_globally":null}`,
		`{"hide_globally":false}`, `{"hide_globally":"x"}`, `{"title":1}`, `{"title":"a","title":null}`, `{"hide_globally":true,"hide_globally":null}`, `null`, `[]`, `""`, ``, `{"id":1,"user_id":1002,"title":"other ids"}`, `{"title":"News"}`,
	} {
		add(fmt.Sprintf("change with %q", body), send("PUT", "/v1/categories/2001", body, ownerKey))
	}
	odd("change with a zero", send("PUT", "/v1/categories/2001", `{"title":"a\u0000"}`, ownerKey), serverError)
	odd("change to a title that is too long", send("PUT", "/v1/categories/2001", `{"title":"`+long.String()+`"}`, ownerKey), serverError)
	lists("after the changes")

	mark := func(id string) func(key string) string {
		return func(key string) string { return bare("PUT", "/v1/categories/"+id+"/mark-all-as-read", key) }
	}
	for _, id := range []string{"0", "x", "-1", "99", "9223372036854775808"} {
		each("mark as read "+id, mark(id), "")
	}
	each("mark as read a number that is too large", mark("9223372036854775807"), wideNumber)
	for _, id := range []string{"2001", "2001", "2002", "2011"} {
		each("mark as read "+id, mark(id), "")
	}
	add("mark as read with a body", send("PUT", "/v1/categories/2003/mark-all-as-read", `{`, ownerKey))
	lists("after some are read")

	remove := func(id string) func(key string) string {
		return func(key string) string { return bare("DELETE", "/v1/categories/"+id, key) }
	}
	for _, id := range []string{"0", "x", "-1", "99", "9223372036854775808", "2012", "2001", "2001", "+2002"} {
		each("remove "+id, remove(id), "")
	}
	each("remove a number that is too large", remove("9223372036854775807"), wideNumber)
	add("change of a removed one", send("PUT", "/v1/categories/2001", `{"title":"x"}`, ownerKey))
	add("mark a removed one as read", mark("2001")(ownerKey))
	add("remove the last category of a user", remove("2021")(lastKey))
	lists("after some are removed")
	add("a category after the last one", send("POST", "/v1/categories", `{"title":"all"}`, lastKey))
	add("the title of a removed one", send("POST", "/v1/categories", `{"title":"News"}`, ownerKey))
	lists("at the end")
	return out
}

// numbersInPair are the ids that either of the two requests can have.
var numbersInPair = regexp.MustCompile(`"id":\d+|/200[34]\b`)

// comparePairs sends two requests at once that both find the tables as they were before. Nobody can say which of the two comes
// first, so only what both get together counts.
func comparePairs(sides []*side, count func(name, differs string, lines []string)) error {
	for _, s := range sides {
		if err := s.start(nil); err != nil {
			return err
		}
	}
	twin := func(title string) string { return fmt.Sprintf(`{"title":%q}`, title) }
	for _, pair := range []struct {
		name     string
		requests [2]string
	}{
		{"two new categories with the same title", [2]string{send("POST", "/v1/categories", twin("Twin"), ownerKey), send("POST", "/v1/categories", twin("Twin"), ownerKey)}},
		{"two new categories with a title in another case", [2]string{send("POST", "/v1/categories", twin("Twin"), ownerKey), send("POST", "/v1/categories", twin("TWIN"), ownerKey)}},
		{"two changes to the same title", [2]string{send("PUT", "/v1/categories/2003", twin("Twin"), ownerKey), send("PUT", "/v1/categories/2004", twin("Twin"), ownerKey)}},
		{"one category removed twice", [2]string{bare("DELETE", "/v1/categories/2004", ownerKey), bare("DELETE", "/v1/categories/2004", ownerKey)}},
	} {
		var answers, rows, logs [2][]string
		for at, s := range sides {
			s.lines()
			lock, err := s.store.Begin()
			if err != nil {
				return err
			}
			defer lock.Rollback()
			// With this lock, everybody can still read.
			if _, err := lock.Exec("LOCK TABLE categories IN SHARE MODE"); err != nil {
				return err
			}
			got := make(chan string, len(pair.requests))
			for _, request := range pair.requests {
				go func() {
					answer, err := s.ask("", request)
					if err != nil {
						answer.body = err.Error()
					}
					// The reasons for a mistake of the server have a test of their own.
					if answer.status == http.StatusInternalServerError {
						answer.body = ""
					}
					got <- fmt.Sprint(answer.status, " ", answer.body)
				}()
			}
			if err := s.waitForLocks(len(pair.requests)); err != nil {
				return fmt.Errorf("%s, %s: %w", s.name, pair.name, err)
			}
			if err := lock.Rollback(); err != nil {
				return err
			}
			for range pair.requests {
				answers[at] = append(answers[at], numbersInPair.ReplaceAllString(<-got, "number"))
			}
			slices.Sort(answers[at])
			stored, err := s.store.Query("SELECT title FROM categories WHERE upper(title) = 'TWIN' UNION ALL SELECT 'changed or removed: ' || count(*) FROM categories WHERE id IN (2003, 2004) ORDER BY 1")
			if err != nil {
				return err
			}
			for stored.Next() {
				var title string
				if err := stored.Scan(&title); err != nil {
					return err
				}
				rows[at] = append(rows[at], title)
			}
			if err := stored.Err(); err != nil {
				return err
			}
			if _, err := s.store.Exec("DELETE FROM categories WHERE id > 5000 AND upper(title) = 'TWIN'; UPDATE categories SET title = 'twin ' || id WHERE id IN (2003, 2004)"); err != nil {
				return err
			}
		}
		var lines []string
		for _, part := range [][2][]string{answers, rows} {
			if !slices.Equal(part[0], part[1]) {
				lines = append(lines, fmt.Sprintf("Miniflux %q, ours %q", part[0], part[1]))
			}
		}
		// The line about an answer comes after it.
		time.Sleep(pause)
		for at, s := range sides {
			for _, line := range s.lines() {
				logs[at] = append(logs[at], numbersInPair.ReplaceAllString(line, "number"))
			}
			slices.Sort(logs[at])
		}
		count(pair.name, "", append(lines, differencesInLines(logs[0], logs[1])...))
	}
	for _, s := range sides {
		if err := s.stop(); err != nil {
			return err
		}
	}
	return nil
}

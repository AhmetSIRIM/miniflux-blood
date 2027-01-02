package main

import (
	"fmt"
	"slices"
	"strings"
)

// keptOpen leaves the connection to the server, which says in its answer whether it closes it.
func keptOpen(request string) string {
	return strings.Replace(request, "Connection: close\r\n", "", 1)
}

// bodies returns requests whose bodies end near a limit, or are only read in part, and others with odd numbers and paths.
func bodies() []exchange {
	const limit = 1 << 20
	admin, user := "X-Auth-Token: "+apiKey, "X-Auth-Token: key of slow"
	var out []exchange
	add := func(name, request string) { out = append(out, exchange{name: name, request: request}) }
	odd := func(name, request, why string) {
		out = append(out, exchange{name: name, request: request, differs: why})
	}
	spaces := func(count int) string { return strings.Repeat(" ", count) }

	for _, page := range [][2]string{{"POST", "/v1/api%2Dkeys"}, {"POST", "/v1/%61pi-keys"}, {"PUT", "/v1/%75sers/1"}, {"PUT", "/v1/users/%31"}, {"POST", "/%761/user%73"}, {"POST", "/v1/%63ategories"}, {"PUT", "/v1/categories/%31"}, {"PUT", "/v1/%66eeds/1"}} {
		for _, size := range []int{300_000, limit} {
			add(fmt.Sprintf("%s %s with %d bytes", page[0], page[1], size), send(page[0], page[1], padded(size), admin))
			add(fmt.Sprintf("%s %s with %d bytes in pieces", page[0], page[1], size), chunked(page[0], page[1], []string{padded(size)}, admin))
		}
		odd(page[0]+" "+page[1]+" above the limit", send(page[0], page[1], padded(limit+1), admin), tooLong)
		add(page[0]+" "+page[1]+" above the limit in pieces", chunked(page[0], page[1], []string{padded(limit + 1)}, admin))
	}
	odd("long body for an escaped page that reads none", send("POST", "/v1/%6De", padded(300_000), admin), unreadBody)

	for _, page := range [][2]string{{"POST", "/v1/api-keys"}, {"PUT", "/v1/users/1"}, {"POST", "/v1/users"}, {"PUT", "/v1/users/abc"}, {"POST", "/v1/categories"}, {"PUT", "/v1/categories/1"}, {"PUT", "/v1/categories/99"}, {"PUT", "/v1/feeds/99"}, {"PUT", "/v1/feeds/0"}} {
		for _, sent := range [][2]string{
			{"a number that the limit cuts", spaces(limit-1) + "12"},
			{"a number at the limit", spaces(limit-1) + "1"},
			{"a number before the limit", spaces(limit-2) + "1 2"},
			{"a text that ends at the limit", spaces(limit-2) + `""1`},
			{"an object that ends at the limit", spaces(limit-2) + "{}1"},
			{"an object, and more than the limit", "{}" + spaces(limit)},
			{"an object, and more than Go skips", "{}" + spaces(300_000)},
			{"an object, and less than Go skips", "{}" + spaces(200_000)},
			{"a mistake, and more than the limit", "x" + spaces(limit)},
			{"a mistake, and more than Go skips", "x" + spaces(300_000)},
			{"a wrong type, and more than the limit", `{"description":1,"username":1,"title":1}` + spaces(limit)},
			{"a long object, and more than Go skips", padded(500_000) + spaces(600_000)},
			{"a long object, and more than Go skips or has read", padded(600_000) + spaces(448_577)},
			{"a long object", padded(300_000)},
			{"a mistake in a long text", `{"x":"` + strings.Repeat("a", 300_000) + "\n" + spaces(600_000)},
		} {
			for _, sender := range [][2]string{{"administrator", admin}, {"user", user}, {"nobody", "X-Auth-Token: wrong"}} {
				body, key := sent[1], sender[1]
				name := fmt.Sprintf("%s %s with %s as %s", page[0], page[1], sent[0], sender[0])
				add(name+" in pieces", keptOpen(chunked(page[0], page[1], []string{body}, key)))
				if len(body) <= limit {
					add(name, keptOpen(send(page[0], page[1], body, key)))
				}
			}
		}
	}
	odd("body above the limit from a user without rights", send("POST", "/v1/users", padded(limit+1), user), tooLong)
	odd("body above the limit for a category that does not exist", send("PUT", "/v1/categories/99", padded(limit+1), admin), tooLong)
	odd("body above the limit for no number", send("PUT", "/v1/users/abc", padded(limit+1), admin), tooLong)
	odd("object, and more spaces than the limit", send("PUT", "/v1/users/1", "{}"+spaces(limit), admin), tooLong)
	pieces := slices.Repeat([]string{spaces(8_000)}, 50)
	odd("much more than is read, in many pieces", keptOpen(chunked("PUT", "/v1/users/1", append([]string{padded(300_000)}, pieces...), admin)), partsRead)
	for _, sizes := range [][2]int{{3_600, 266_239}, {4_096, 266_304}} {
		odd(fmt.Sprintf("object of %d bytes, and %d in all", sizes[0], sizes[1]), keptOpen(send("PUT", "/v1/users/1", padded(sizes[0])+spaces(sizes[1]-sizes[0]), admin)), partsRead)
	}
	broken := send("PUT", "/v1/users/1", `{"x":"\u1zzz"}`, admin)
	out = append(out, exchange{name: "mistake in the middle of a pause", request: broken[:len(broken)-4], later: broken[len(broken)-4:], differs: textsRead})
	for _, size := range []int{1<<18 - 1, 1 << 18, 1<<18 + 1, 300_000} {
		for _, path := range []string{"/v1/me", "/v1/nothing"} {
			name := fmt.Sprintf("GET %s with %d bytes", path, size)
			add(name+" in pieces", keptOpen(chunked("GET", path, []string{strings.Repeat("a", size)}, admin)))
			if size <= 1<<18 {
				add(name, keptOpen(withBody("GET", path, size, admin)))
			} else {
				odd(name, keptOpen(withBody("GET", path, size, admin)), unreadBody)
			}
		}
		add(fmt.Sprintf("another type with %d bytes", size), keptOpen(sendAs("text/plain", "POST", "/v1/users", padded(size), admin)))
		add(fmt.Sprintf("another type with %d bytes in pieces", size), strings.Replace(keptOpen(chunked("POST", "/v1/users", []string{padded(size)}, admin)), "application/json", "text/plain", 1))
	}

	zeros := strings.Repeat("0", 120_000)
	for _, rate := range [][2]string{
		{"a small exponent", "1e-99999999999999999999"}, {"a large exponent", "1e99999999999999999999"}, {"zero with a large exponent", "0e99999999999999999999"},
		{"10000 places", "0." + strings.Repeat("0", 9_999) + "1e10000"}, {"120000 places", "0." + zeros + "1e120001"},
	} {
		add("playback rate with "+rate[0], send("PUT", "/v1/users/4", `{"media_playback_rate":`+rate[1]+`}`, user))
	}
	odd("playback rate with 120000 zeros", send("PUT", "/v1/users/4", `{"media_playback_rate":1`+zeros+`e-120000}`, user), longValue)
	// The letter becomes an "i" in lower case.
	for _, kind := range []string{"appl\u0130cation/json", "application/j\u017fon", "application/json; \u0130=1; i=2"} {
		add("new key with type "+kind, sendAs(kind, "POST", "/v1/api-keys", `{"description":"odd type `+kind+`"}`, admin))
	}

	for _, name := range []string{"a%FFb", "%C3", "a%ED%A0%80", "%00%FF"} {
		if name == "%00%FF" {
			odd("user "+name, get("/v1/users/"+name, admin), oddPath)
			continue
		}
		odd("user "+name, get("/v1/users/"+name, admin), oddName)
		odd("user "+name+" without rights", get("/v1/users/"+name, user), oddBytes)
		odd("change of user "+name, send("PUT", "/v1/users/"+name, "{}", admin), oddBytes)
		odd("remove key "+name, bare("DELETE", "/v1/api-keys/"+name, admin), oddBytes)
	}
	for _, name := range []string{"...", "me..", ".a..", "a.", "..a"} {
		add("new user "+name, send("POST", "/v1/users", `{"username":"`+name+`","password":"secret1"}`, admin))
		for _, form := range []string{name, strings.ReplaceAll(name, ".", "%2e"), strings.Replace(name, ".", "%2E", 1)} {
			if name == "..a" {
				add("user "+form, get("/v1/users/"+form, admin))
			} else {
				odd("user "+form, get("/v1/users/"+form, admin), oddPath)
			}
		}
		add("login of "+name, get("/v1/me", "Authorization: "+basic(name, "secret1")))
	}
	// This is the last one, because the databases are not the same after it.
	odd("body that is too long after its first value", send("POST", "/v1/api-keys", `{"description":"padded"}`+strings.Repeat(" ", 1<<20), admin), tooLong)
	return out
}

// withoutLogin returns requests with bodies that nobody has to read. Some of them never end.
func withoutLogin(base string) []exchange {
	const pieces = "Transfer-Encoding: chunked"
	var out []exchange
	for _, page := range []struct {
		method, path, differs string
	}{
		{"GET", "/readyz", checkBody}, {"POST", "/readiness", checkBody}, {"GET", base + "/healthcheck", checkBody}, {"HEAD", base + "/healthcheck", checkBody},
		{"GET", "/ready%7A", checkBody}, {"GET", base + "/%68ealthcheck", checkBody},
		{"GET", "/liveness", ""}, {"POST", "/healthz", ""}, {"GET", base + "/v1/me", ""}, {"POST", base + "/v1/users", ""}, {"PUT", base + "/v1/%75sers/1", ""}, {"POST", base + "/v1/categories", ""}, {"PUT", base + "/v1/%63ategories/1", ""}, {"PUT", base + "/v1/%66eeds/1", ""}, {"GET", base + "/v1/nothing", ""},
	} {
		name := page.method + " " + page.path
		for _, request := range [][2]string{
			{"a piece", bare(page.method, page.path, pieces) + "1\r\na\r\n0\r\n\r\n"},
			{"pieces that never end", bare(page.method, page.path, pieces) + strings.Repeat("1\r\na\r\n", 1000)},
			{"a body that never comes", bare(page.method, page.path, "Content-Length: 1")},
			{"a long body that never comes", bare(page.method, page.path, "Content-Length: 300000")},
			{"a body for the status 100", keptOpen(bare(page.method, page.path, "Content-Length: 1", "Expect: 100-continue"))},
			{"pieces for the status 100", keptOpen(bare(page.method, page.path, pieces, "Expect: 100-continue"))},
		} {
			out = append(out, exchange{name: name + " with " + request[0], request: request[1], differs: page.differs})
		}
	}
	return out
}

// continued returns requests of clients that wait for the status 100 before they send the body.
func continued() []exchange {
	const json, text = "application/json", "text/plain"
	admin, user := "X-Auth-Token: "+apiKey, "X-Auth-Token: key of slow"
	var out []exchange
	for _, asked := range []struct {
		name, method, path, kind, key, body, differs string
	}{
		{"wrong key", "GET", "/v1/me", json, "X-Auth-Token: wrong", "{}", earlyBody},
		{"page without a body", "GET", "/v1/me", json, admin, "{}", earlyBody},
		{"no such page", "GET", "/v1/nothing", json, admin, "{}", earlyBody},
		{"another method", "PUT", "/v1/me", json, admin, "{}", earlyBody},
		{"another type", "POST", "/v1/users", text, admin, "{}", earlyBody},
		{"no right to do this", "GET", "/v1/users", json, user, "{}", earlyBody},
		{"no number", "PUT", "/v1/users/abc", json, admin, "{}", earlyBody},
		{"body that is read", "PUT", "/v1/users/1", json, admin, "{}", ""},
		{"body that is read with its last space", "PUT", "/v1/users/1", json, admin, "{}" + strings.Repeat(" ", 62), ""},
		{"body that is read but for its last space", "PUT", "/v1/users/1", json, admin, "{}" + strings.Repeat(" ", 63), ""},
	} {
		whole := keptOpen(sendAs(asked.kind, asked.method, asked.path, asked.body, asked.key, "Expect: 100-continue"))
		inPieces := keptOpen(chunked(asked.method, asked.path, []string{asked.body}, asked.key, "Expect: 100-continue"))
		if asked.kind != json {
			inPieces = strings.Replace(inPieces, json, asked.kind, 1)
		}
		for _, request := range [][2]string{{"", whole}, {" in pieces", inPieces}} {
			head, body, _ := strings.Cut(request[1], "\r\n\r\n")
			out = append(out, exchange{name: "status 100, " + asked.name + request[0], request: head + "\r\n\r\n", later: body, differs: asked.differs})
		}
	}
	return out
}

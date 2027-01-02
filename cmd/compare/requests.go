package main

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// refusedStart is an environment that both programs refuse.
type refusedStart struct {
	variables []string
	differs   string
}

const (
	transport    = "the HTTP server of Blood answers it by itself, with other words"
	oddPath      = "the router of Blood does not give this path to the API"
	redirected   = "the HTTP server of Blood says how long the answer to GET is"
	webPages     = "the web pages are not written yet"
	longValue    = "a long value is cut in the log"
	serverError  = "the reason of an error in the server is only in the log"
	longTitle    = "the reason of an error in the server is only in the log, which has the start of a long value"
	oddBytes     = "a str of Blood only holds UTF-8, so the log has another character"
	oddName      = "the reason of an error in the server is only in the log, which has another character for a byte that is no UTF-8"
	resetContent = "the HTTP client of Blood takes no content with the status 205"
	cutAnswer    = "the HTTP client of Blood does not say whether an answer had begun"
	lostFailure  = "a failure that cannot be stored with its feed is in the log"
	cutBody      = "the HTTP server of Blood closes the connection when a body ends early"
	smallBody    = "the pages for settings take at most 1 MiB, so that a wrong key cannot fill the memory with more"
	smallPieces  = "the sizes of the pieces of a body count too, and have 64 KiB more than the limit"
	ownZone      = "a time zone that the system does not know changes nothing, and Miniflux uses the one of the computer"
	ruleZone     = "the variable TZ has a rule, which Go does not know"
	numberZone   = "the driver of Miniflux takes the time of a database with such a time zone for another one"
	patternSize  = "the size of a pattern that is nearly too large is counted in another way"
	wideNumber   = "a number that is too large for its column is compared with it, and is not a mistake"
	unreadBody   = "a body that says that it is longer than what Go skips is refused before the login if no page reads it"
	partsRead    = "how much Go reads of a body before it answers depends on its buffers and on the pieces"
	textsRead    = "the text of a mistake has what Go had read by then"
	checkBody    = "the checks of the database take no body"
	earlyBody    = "the HTTP server of Blood asks for the body before the login is checked"
	oldProtocol  = "the HTTP server of Blood always answers with HTTP/1.1, and says that it closes the connection"
	unreadable   = "the client of PostgreSQL does not say which column has a value that it cannot read"
	patternWords = "a pattern with a mistake is shown, but not what kind of mistake it is"
	deadServer   = "the HTTP client of Blood has other words for a server that does not answer"
	brokenFeed   = "a document with a mistake is refused with other words"
	brokenBody   = "a document that is broken or comes too late is refused with other words"
	needsProxy   = "the HTTP client of Blood has no proxies, so nothing is sent"
	ownAuthority = "the HTTP client of Blood takes no certificate that the system does not know"
	repetitive   = "a feed is refused if its entries would repeat too much of what it says about itself"
	tooLong      = "a body that says that it is too long is refused before it is read, and before the login"
)

// limits says what may differ for these reasons. For the others, that is everything.
var limits = map[string]limit{
	serverError: {parts: []string{"body"}, row: differInError("error: ")},
	redirected:  {parts: []string{"Content-Length"}},
	numberZone:  {parts: []string{"body"}},
	ruleZone: {parts: []string{"body"}, line: func(expected, actual string) bool {
		before, _, hasTime := strings.Cut(expected, "before=")
		return hasTime && strings.HasPrefix(actual, before+"before=")
	}},
	ownZone:   {parts: []string{"body"}},
	checkBody: {ours: map[string]string{"status": "413", "body": "Content Too Large\n", "X-Content-Type-Options": "[nosniff]"}},
	partsRead: {parts: []string{"Connection"}},
	textsRead: {parts: []string{"body"}, line: func(expected, actual string) bool {
		return strings.HasPrefix(expected, `level=WARN msg="Bad Request" error="invalid escape sequence `) && strings.HasPrefix(actual, `level=WARN msg="Bad Request" error="invalid escape sequence `)
	}},
	unreadable: {parts: []string{"body"}, line: func(expected, actual string) bool {
		before, _, isScan := strings.Cut(expected, "sql: Scan error on column")
		return isScan && strings.HasPrefix(actual, before+"sql: a column has a value that does not fit")
	}},
	patternWords: {parts: []string{"body"}, line: func(expected, actual string) bool {
		const mark = "error parsing regexp: "
		before, _, _ := strings.Cut(expected, mark)
		return strings.HasPrefix(actual, before+mark+"invalid pattern: ")
	}},
	earlyBody:    {parts: []string{"Continue"}},
	oldProtocol:  {parts: []string{"Connection", "Protocol"}},
	deadServer:   {parts: []string{"body"}, line: sameUntil(`\": `), row: differInError(`": `)},
	needsProxy:   {parts: []string{"body"}, line: sameUntil("error="), row: differInError("error: ")},
	cutAnswer:    {parts: []string{"body"}, line: sameUntil(`\": `), row: differInError("")},
	ownAuthority: {parts: []string{"body"}, line: sameUntil("error=")},
	brokenBody:   {parts: []string{"body"}, line: sameUntil("unable to read response body: "), row: differInError("HTTP body: ")},
	brokenFeed:   {parts: []string{"body"}, line: sameUntil(" feed: "), row: differInError(" feed: ")},
	oddBytes:     {line: isLineWithBytes},
	oddName:      {parts: []string{"body"}, line: isLineWithBytes},
	longValue:    {line: isCutLine},
	longTitle:    {parts: []string{"body"}, line: isCutLine},
}

// sameUntil returns whether two lines are the same up to the first of these marks, which both must have.
func sameUntil(mark string) func(expected, actual string) bool {
	return func(expected, actual string) bool {
		before, _, isMarked := strings.Cut(expected, mark)
		return isMarked && strings.HasPrefix(actual, before+mark)
	}
}

func isCutLine(expected, actual string) bool {
	before, after, isCut := strings.Cut(actual, "...[cut]")
	return isCut && strings.HasPrefix(expected, before) && strings.HasSuffix(expected, after)
}

// limit has the names of the parts of an answer that may differ, and what may differ in a line of the log.
type limit struct {
	parts []string
	line  func(expected, actual string) bool
	// row is the same for the first row of a table that differs.
	row func(expected, actual string) bool
	// ours has parts that may only differ if they are this in our answer. A status among them has to differ.
	ours map[string]string
}

var escapedByte = regexp.MustCompile(`\\x[89a-f][0-9a-f]`)

func isLineWithBytes(expected, actual string) bool {
	return escapedByte.ReplaceAllString(expected, "\uFFFD") == actual
}

// unexplained returns the differences that the reason is not about.
func unexplained(reason string, lines []string) []string {
	limit, isLimited := limits[reason]
	if !isLimited {
		return nil
	}
	var out []string
	if status := limit.ours["status"]; status != "" && !slices.ContainsFunc(lines, func(line string) bool { return strings.HasPrefix(line, "status: ") }) {
		out = append(out, "status: both programs have the same, and ours should be "+status)
	}
	for _, line := range lines {
		name, _, _ := strings.Cut(line, ": ")
		if part, isKnown := limit.ours[name]; isKnown && strings.HasSuffix(line, ", ours "+strconv.Quote(part)) {
			continue
		}
		if expected, actual, isRow := strings.Cut(strings.TrimPrefix(line, rowOfMiniflux), ourRow); isRow {
			if limit.row == nil || !limit.row(expected, actual) {
				out = append(out, line)
			}
			continue
		}
		expected, actual, isLog := strings.Cut(strings.TrimPrefix(line, inLogOfMiniflux), inOurLog)
		if isLog && (limit.line == nil || !limit.line(expected, actual)) || !isLog && !slices.Contains(limit.parts, name) {
			out = append(out, line)
		}
	}
	return out
}

var refusals = []refusedStart{
	{variables: []string{"DATABASE_URL=postgres://nobody:x@127.0.0.1:1/none?sslmode=disable"}, differs: "a failed connection has other words"},
	{variables: []string{"HTTP_SERVER_TIMEOUT=0"}},
	{variables: []string{"HTTP_SERVER_TIMEOUT=abc"}},
	{variables: []string{"HTTP_SERVER_MAX_BODY_SIZE=-1"}},
	{variables: []string{"HTTP_SERVER_MAX_BODY_SIZE=x"}},
	{variables: []string{"TRUSTED_REVERSE_PROXY_NETWORKS=127.0.0.1"}, differs: "no network can be trusted"},
	{variables: []string{"TRUSTED_REVERSE_PROXY_NETWORKS="}, differs: "no network can be trusted"},
	{variables: []string{"BASE_URL=ftp://example.org"}},
	{variables: []string{"BASE_URL=example.org/x"}},
	{variables: []string{"LOG_LEVEL=loud"}},
	{variables: []string{"DISABLE_API=maybe"}},
	{variables: []string{"MAINTENANCE_MODE=2"}},
	{variables: []string{"DISABLE_LOCAL_AUTH=1"}},
	{variables: []string{"CREATE_ADMIN=1", "ADMIN_USERNAME=", "ADMIN_PASSWORD=test123"}},
	{variables: []string{"CREATE_ADMIN=1", "ADMIN_USERNAME=a b", "ADMIN_PASSWORD=test123"}},
	{variables: []string{"CREATE_ADMIN=1", "ADMIN_USERNAME=new", "ADMIN_PASSWORD=short"}},
	{variables: []string{"CREATE_ADMIN=1", "ADMIN_USERNAME=a\u0345", "ADMIN_PASSWORD=test123"}},
	{variables: []string{"CREATE_ADMIN=1", "ADMIN_USERNAME=new", "ADMIN_PASSWORD=\xff"}, differs: "a str of Blood only holds UTF-8"},
	{variables: []string{"CREATE_ADMIN=1", "ADMIN_USERNAME=a\xff", "ADMIN_PASSWORD=test123"}, differs: "a str of Blood only holds UTF-8"},
	{variables: []string{"ADMIN_PASSWORD_FILE=/nowhere"}},
	{variables: []string{"ADMIN_USERNAME_FILE=/"}, differs: "nobody has to read which call failed"},
	{variables: []string{"DATABASE_URL=user=postgres password=postgres dbname=miniflux2 sslmode=disable", "PGPORT=1", "LOG_LEVEL=error"}, differs: "a failed connection has other words"},
	{variables: []string{"DATABASE_URL=user=postgres password=postgres dbname=miniflux2 sslmode=disable", "PGPORT=1"}, differs: "a failed connection has other words"},
	{variables: []string{"BASE_URL=http://example.org/a b"}, differs: "Miniflux crashes"},
	{variables: []string{"BASE_URL=http://example.org/%zz"}, differs: "a mistake in an address has other words"},
	{variables: []string{"BASE_URL=http://[::1"}, differs: "a mistake in an address has other words"},
	{variables: []string{"YOUTUBE_EMBED_URL_OVERRIDE=https://videos.example/%zz", "DISABLE_LOCAL_AUTH=1"}, differs: "a mistake in an address has other words"},
	{variables: []string{"YOUTUBE_EMBED_URL_OVERRIDE=https://videos.example/%zz", "BASE_URL=example.org/x"}},
	{variables: []string{"BATCH_SIZE=0"}},
	{variables: []string{"POLLING_FREQUENCY=x"}},
	{variables: []string{"POLLING_SCHEDULER=none"}},
	{variables: []string{"SCHEDULER_ROUND_ROBIN_MIN_INTERVAL=1441"}},
	{variables: []string{"SCHEDULER_ROUND_ROBIN_MAX_INTERVAL=59"}},
	{variables: []string{"SCHEDULER_ENTRY_FREQUENCY_MIN_INTERVAL=301", "SCHEDULER_ENTRY_FREQUENCY_MAX_INTERVAL=300"}},
	{variables: []string{"SCHEDULER_ENTRY_FREQUENCY_MAX_INTERVAL=4", "SCHEDULER_ROUND_ROBIN_MAX_INTERVAL=59"}},
	{variables: []string{"SCHEDULER_ROUND_ROBIN_MAX_INTERVAL=59", "DATABASE_MIN_CONNS=9", "DATABASE_MAX_CONNS=8"}},
	{variables: []string{"SCHEDULER_ROUND_ROBIN_MAX_INTERVAL=59", "DISABLE_LOCAL_AUTH=1"}},
	{variables: []string{"SCHEDULER_ROUND_ROBIN_MAX_INTERVAL=59", "BASE_URL=example.org/x"}},
	{variables: []string{"SCHEDULER_ENTRY_FREQUENCY_FACTOR=0"}},
	{variables: []string{"SCHEDULER_ENTRY_FREQUENCY_MAX_INTERVAL=0"}},
	{variables: []string{"SCHEDULER_ENTRY_FREQUENCY_MIN_INTERVAL=-1"}},
	{variables: []string{"SCHEDULER_ROUND_ROBIN_MAX_INTERVAL=1.5"}},
	{variables: []string{"SCHEDULER_ROUND_ROBIN_MIN_INTERVAL=0"}},
	{variables: []string{"PORT=-5"}},
	{variables: []string{"PORT=+70000"}},
	{variables: []string{"LISTEN_ADDR=127.0.0.1:-5"}},
	{variables: []string{"LISTEN_ADDR=127.0.0.1:+99999"}},
	{variables: []string{"LISTEN_ADDR=nowhere"}},
	{variables: []string{"LISTEN_ADDR=127.0.0.1:99999"}},
	{variables: []string{"LISTEN_ADDR=127.0.0.1]:1"}},
	{variables: []string{"LISTEN_ADDR=[::1"}},
	{variables: []string{"LISTEN_ADDR=[[::1]:1"}},
	{variables: []string{"CERT_FILE=/none", "KEY_FILE=/none"}, differs: "TLS is refused before its files are read"},
}

func settings(server *feedServer) []setting {
	key, password := "X-Auth-Token: "+apiKey, "Authorization: "+basic(adminName, adminPassword)
	agent := "User-Agent: compare \"1\" = é"
	var defaults []exchange
	add := func(name, request string) { defaults = append(defaults, exchange{name: name, request: request}) }
	odd := func(name, request, why string) {
		defaults = append(defaults, exchange{name: name, request: request, differs: why})
	}

	for _, path := range []string{"/liveness", "/healthz", "/readiness", "/readyz", "/healthcheck"} {
		for _, method := range []string{"GET", "HEAD", "POST", "PUT", "DELETE", "OPTIONS", "PATCH"} {
			if path == "/healthcheck" && method != "GET" && method != "HEAD" {
				odd(method+" "+path, bare(method, path), webPages)
				continue
			}
			add(method+" "+path, bare(method, path))
		}
	}
	for _, path := range []string{"/v1/me", "/v1/version", "/v1/", "/v1/nothing", "/v1/me/", "/v1/me/more"} {
		for _, method := range []string{"GET", "HEAD", "POST", "PUT", "DELETE", "OPTIONS", "PATCH", "TRACE"} {
			add(method+" "+path+" without a login", bare(method, path, agent))
			add(method+" "+path+" with a password", bare(method, path, password, agent))
			add(method+" "+path+" with a key", bare(method, path, key, agent))
		}
	}
	for name, header := range map[string]string{
		"lower case scheme":   "Authorization: basic " + strings.TrimPrefix(basic(adminName, adminPassword), "Basic "),
		"other scheme":        "Authorization: Bearer abc",
		"no value":            "Authorization: Basic",
		"two spaces":          "Authorization: Basic  " + strings.TrimPrefix(basic(adminName, adminPassword), "Basic "),
		"no base64":           "Authorization: Basic %%%",
		"no padding":          "Authorization: Basic YWRtaW46dGVzdDEyMw",
		"no colon":            "Authorization: Basic YWRtaW4=",
		"wrong password":      "Authorization: " + basic(adminName, "wrong"),
		"wrong name":          "Authorization: " + basic("Nobody Else", adminPassword),
		"upper case name":     "Authorization: " + basic("ADMIN", adminPassword),
		"no name":             "Authorization: " + basic("", adminPassword),
		"no password":         "Authorization: " + basic(adminName, ""),
		"colon in password":   "Authorization: " + basic(adminName, "a:b"),
		"user without one":    "Authorization: " + basic("nobody", "x"),
		"long password":       "Authorization: " + basic(adminName, strings.Repeat("x", 100)),
		"quotes in a name":    "Authorization: " + basic(`a"b\c=d é`, "x"),
		"two headers":         password + "\r\nAuthorization: " + basic(adminName, "wrong"),
		"wrong one first":     "Authorization: " + basic(adminName, "wrong") + "\r\n" + password,
		"empty":               "Authorization: ",
		"bytes in a password": "Authorization: " + basic("binary", "pass\xe9word"),
		"other bytes":         "Authorization: " + basic("binary", "pass\xffword"),
		"replaced bytes":      "Authorization: " + basic("binary", "pass\ufffdword"),
	} {
		add("login, "+name, get("/v1/version", header))
	}
	for _, char := range []string{"\u200b", "\u00ad", "\u202e", "\ufeff", "\ue000", "\u0378", "\ufdd0", "\U000e0001", "\U0010ffff", "\u00a0", "\u2028", "\ufffd", "\x7f", "\x7f ", "\\", "\u0301", "é", "👋"} {
		add("login, name with "+strconv.QuoteToASCII(char), get("/v1/me", "Authorization: "+basic("a"+char, "x")))
		if char[0] != '\x7f' {
			add("agent with "+strconv.QuoteToASCII(char), get("/v1/me", "User-Agent: a"+char))
		}
	}
	for name, header := range map[string]string{
		"wrong":            "X-Auth-Token: wrong",
		"empty":            "X-Auth-Token: ",
		"empty, password":  "X-Auth-Token: \r\n" + password,
		"wrong, password":  "X-Auth-Token: wrong\r\n" + password,
		"two":              key + "\r\nX-Auth-Token: wrong",
		"two, wrong first": "X-Auth-Token: wrong\r\n" + key,
		"two, empty first": "X-Auth-Token: \r\n" + key,
		"lower case name":  "x-auth-token: " + apiKey,
		"spaces around":    "X-Auth-Token:   " + apiKey + "  ",
		"bytes":            "X-Auth-Token: \xff\xfe",
		"long":             "X-Auth-Token: " + strings.Repeat("k", 100_000),
	} {
		add("key, "+name, get("/v1/version", header))
	}
	const longest = 1024
	add("longest agent", get("/v1/me", "User-Agent: "+strings.Repeat("a", longest)))
	odd("too long agent", get("/v1/me", "User-Agent: "+strings.Repeat("a", longest+1)), longValue)
	odd("too long agent with a letter of two bytes", get("/v1/me", "User-Agent: "+strings.Repeat("a", longest-1)+"é"), longValue)
	add("longest address", get("/v1/"+strings.Repeat("a", longest-len("/v1/"))))
	odd("too long address", get("/v1/"+strings.Repeat("a", longest)), longValue)
	odd("too long name", get("/v1/me", "Authorization: "+basic(strings.Repeat("a", longest+1), "x")), longValue)
	for _, origin := range []string{"https://attacker.example", "null", "http://localhost", ""} {
		for _, method := range []string{"GET", "HEAD", "POST", "PUT", "DELETE", "OPTIONS"} {
			// A page for each method, so that the login is what refuses.
			path := "/v1/users/1"
			if origin == "" || method == "GET" || method == "HEAD" {
				path = "/v1/version"
			}
			add(method+" from origin "+origin, bare(method, path, password, "Origin: "+origin))
			add(method+" from origin "+origin+" with a key", bare(method, "/v1/me", key, "Origin: "+origin))
		}
	}
	for _, kind := range []string{"", "Content-Type: text/html", "Content-Type: application/json", "Content-Type: ;;;"} {
		headers := []string{password}
		if kind != "" {
			headers = append(headers, kind)
		}
		add("body of type "+kind, withBody("POST", "/v1/me", 10, headers...))
	}
	for _, accepted := range []string{
		"gzip", "br", "deflate", "gzip, deflate, br", "deflate, gzip", "*", "identity", "gzip;q=0", "br;q=0.1, gzip;q=0.9",
		"GZIP", "x-gzip", "", "gzip;q=0, br;q=0, deflate", "zstd", ",,gzip", "gzip ; q=1", "br;q=abc",
		"br;q=.5", "br;q=5.", "br;q=+1", "br;q=-0", "br;q=-1", "br;q=1e-999", "br;q=inf", "br;q=nan", "br;q=Infinity", "br;q=0x1", "br;q=", "br;q= 1", "br;x=1", "br;q=1;x=1", "br;q=0.0", "br;q=1e", "br;q=１",
	} {
		add("long answer for "+accepted, get("/v1/me", password, "Accept-Encoding: "+accepted))
		add("short answer for "+accepted, get("/v1/version", password, "Accept-Encoding: "+accepted))
	}
	for _, weight := range []string{"1e999", "0x1p-2", "1_0"} {
		odd("long answer for br with the weight "+weight, get("/v1/me", password, "Accept-Encoding: br;q="+weight), "Blood reads numbers in another way")
	}
	add("HEAD, packed", bare("HEAD", "/v1/me", password, "Accept-Encoding: gzip"))

	for _, path := range []string{
		"//v1/me", "/v1//me", "/v1", "/v1?a=b", "/v1/?a=b", "/v1/me?a=b&c=%20", "/v1/me?", "/v1/m%65", "/%76%31/me", "//", "/v1/ME", "/liveness?x", "//liveness?x=1&y=%20", "/%6Civeness",
		"/v1/%3Cscript%3E//x", "//evil.example/x", "///evil.example", "/v1/me;a=b", "/v1/me+", "/a//b?c//d", "/v1/%C3%A9", "/v1/me%3Fa",
	} {
		add("GET "+path, get(path, password))
		add("POST "+path, bare("POST", path, password))
	}
	for _, path := range []string{"/v1/./me", "/v1/../v1/me", "/../v1/me", "/v1/me/..", "/v1/me/.", "/v1/../liveness?a=b", "/.", "/.."} {
		add("GET "+path, get(path, password))
	}
	for _, path := range []string{"/v1/%2e%2e/me", "/v1/%00", "/v1/a%5Cb", "/v1/...", "/v1/me%20", "/v1/%01", "/v1/%1F", "/v1/%7F"} {
		add("GET "+path+" without a login", get(path))
		odd("GET "+path, get(path, password), oddPath)
	}
	for _, path := range []string{"//v1/me", "/v1", "/v1/../liveness"} {
		odd("HEAD "+path, bare("HEAD", path), redirected)
	}
	for _, path := range []string{"/v1%2Fme", "/v1/me%2F", "/v1/%zz", "/v1/me%", "/v1/\\", "/v1/é", "/v1/me?a=%zz"} {
		odd("GET "+path, get(path, password), transport)
	}
	for _, path := range []string{"/", "/nothing", "/V1/me", "/liveness/", "/healthcheck/"} {
		odd("GET "+path, get(path), webPages)
	}
	add("absolute address", bare("GET", "http://localhost/v1/me", password))
	odd("HTTP/1.0", "GET /v1/me HTTP/1.0\r\n"+password+"\r\n\r\n", oldProtocol)
	odd("HTTP/1.0, connection kept", "GET /v1/me HTTP/1.0\r\nConnection: keep-alive\r\n"+password+"\r\n\r\n", oldProtocol)
	add("chunked body", "POST /v1/me HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n"+password+"\r\nTransfer-Encoding: chunked\r\n\r\n3\r\nabc\r\n0\r\n\r\n")
	add("body that Go skips", withBody("POST", "/v1/me", 1<<18, password))
	odd("body that Go does not skip", withBody("POST", "/v1/me", 1<<18+1, password), unreadBody)
	add("body without a login", withBody("POST", "/v1/me", 1<<20))
	odd("body without a login, connection kept", "POST /v1/me HTTP/1.1\r\nHost: localhost\r\nContent-Length: 1\r\n\r\na", "the HTTP server of Blood closes the connection when it answers before the body")
	for name, request := range map[string]string{
		"Expect":               "POST /v1/me HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\nExpect: 100-continue\r\nContent-Length: 1\r\n\r\na",
		"login after the body": "POST /v1/me HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\nTrailer: Authorization\r\nTransfer-Encoding: chunked\r\n\r\n0\r\n" + password + "\r\n\r\n",
		"HTTP/1.2":             "GET /v1/me HTTP/1.2\r\nHost: localhost\r\nConnection: close\r\n\r\n",
		"bytes in a header":    get("/v1/me", "X-Bytes: \xff\xfe"),
	} {
		add(name, request)
	}
	for name, request := range map[string]string{
		"OPTIONS *":                   bare("OPTIONS", "*"),
		"unknown Expect":              get("/v1/me", "Expect: nothing"),
		"lines without \\r":           "GET /v1/me HTTP/1.1\nHost: localhost\nConnection: close\n\n",
		"header on two lines":         get("/v1/me", "X-Folded: a\r\n b"),
		"empty Host header":           "GET /v1/me HTTP/1.1\r\nHost:\r\nConnection: close\r\n\r\n",
		"Host header with two ports":  "GET /v1/me HTTP/1.1\r\nHost: x:y:z\r\nConnection: close\r\n" + password + "\r\n\r\n",
		"Host header without a port":  "GET /v1/me HTTP/1.1\r\nHost: localhost:\r\nConnection: close\r\n" + password + "\r\n\r\n",
		"Host header with a word":     "GET /v1/me HTTP/1.1\r\nHost: x:y\r\nConnection: close\r\n" + password + "\r\n\r\n",
		"empty line before the next":  strings.Replace(get("/liveness"), "Connection: close\r\n", "", 1) + "\r\n" + get("/v1/me", password),
		"another scheme":              get("ftp://localhost/v1/me", password),
		"empty line before":           "\r\n" + get("/v1/me", password),
		"two Host headers":            get("/v1/me", "Host: other"),
		"two lengths of the body":     "POST /v1/me HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\nContent-Length: 3\r\nTransfer-Encoding: chunked\r\n\r\n0\r\n\r\n",
		"# in the target":             get("/v1/me#a"),
		"user in the target":          get("http://a:b@localhost/v1/me"),
		"address without a path":      get("http://localhost"),
		"path without a slash":        get("v1/me"),
		"space before the colon":      get("/v1/me", "X-Space : a"),
		"control character in header": get("/v1/me", "X-Control: a\x01b"),
	} {
		odd(name, request, transport)
	}
	add("long header", get("/v1/me", password, "X-Long: "+strings.Repeat("a", 200_000)))
	add("many headers", get("/v1/me", append([]string{password}, strings.Split(strings.Repeat("X-Many: a\n", 490)+"X-Last: a", "\n")...)...))
	odd("too many headers", get("/v1/me", append([]string{password}, strings.Split(strings.Repeat("X-Many: a\n", 500)+"X-Last: a", "\n")...)...), transport)
	odd("GET /v1/%FF", get("/v1/%FF", password), oddBytes)
	odd("login, bytes in a name", get("/v1/me", "Authorization: "+basic("admin\xff", adminPassword)), oddBytes)
	add("login, zero in a name", get("/v1/me", "Authorization: "+basic("admin\x00", adminPassword)))
	odd("no Host header", "GET /v1/me HTTP/1.1\r\nConnection: close\r\n"+password+"\r\n\r\n", transport)
	odd("header without a colon", get("/v1/me", password, "broken"), transport)
	odd("lower case method", bare("get", "/v1/me", password), transport)
	odd("unknown method", bare("BREW", "/v1/me", password), transport)
	odd("HTTP/3.0", "GET /v1/me HTTP/3.0\r\nHost: localhost\r\n\r\n", transport)
	odd("too long header", get("/v1/me", password, "X-Long: "+strings.Repeat("a", 1_100_000)), transport)

	forwarded := func() []exchange {
		var out []exchange
		for _, headers := range [][]string{
			{"X-Forwarded-For: 203.0.113.7"}, {"X-Forwarded-For: 203.0.113.7, 198.51.100.1"}, {"X-Forwarded-For: nonsense"}, {"X-Forwarded-For: "},
			{"X-Forwarded-For: 2001:db8::1"}, {"X-Forwarded-For: fe80::1%eth0"}, {"X-Forwarded-For:  203.0.113.7 , x"}, {"X-Real-Ip: 203.0.113.8"},
			{"X-Forwarded-For: nonsense", "X-Real-Ip: 203.0.113.8"}, {"X-Forwarded-For: 203.0.113.7", "X-Forwarded-For: 198.51.100.1"},
			{"X-Forwarded-For: ::ffff:203.0.113.7"}, {"X-Forwarded-For: 203.0.113.7:80"}, {"X-Forwarded-Proto: HTTPS"}, {"X-Forwarded-Proto: http"}, {"X-Forwarded-Proto: https"}, {},
		} {
			out = append(out, exchange{name: strings.Join(headers, " and "), request: get("/v1/me", headers...)})
		}
		return out
	}

	all := []setting{
		{name: "defaults", exchanges: append(defaults, forwarded()...)},
		{name: "HTTPS", variables: []string{"HTTPS=1"}, exchanges: forwarded()},
		{name: "HTTPS without HSTS", variables: []string{"HTTPS=1", "DISABLE_HSTS=1"}, exchanges: forwarded()},
		{name: "changes", variables: []string{"HTTP_SERVER_MAX_BODY_SIZE=1"}, prepared: prepared, exchanges: slices.Concat(changes(),
			damaged("POST", "/v1/api-keys", key, []string{`{"description":"a","other":[1,{"a":null}]}`, `{"DESCRIPTION":"\u00e9\ud83d\udc4b","description":null}`}, 150),
			damaged("PUT", "/v1/users/2", "X-Auth-Token: key of nobody", []string{
				`{"theme":"dark_serif","entries_per_page":12,"media_playback_rate":1.5,"is_admin":false,"stylesheet":"\u00e9\ud83d\udc4b"}`,
				`{"block_filter_entry_rules":"EntryTitle=a+\nEntryDate=max-age:3d","external_font_hosts":"a.example b.example"}`,
			}, 300),
			changesOfUsers())},
		// The log has the local time, in a zone that the database does not have.
		{name: "categories", variables: []string{"HTTP_SERVER_MAX_BODY_SIZE=1", "LOG_LEVEL=debug", "TZ=Asia/Kathmandu"}, prepared: preparedCategories, exchanges: slices.Concat(changesOfCategories(),
			damaged("POST", "/v1/categories", ownerKey, []string{`{"title":"a","hide_globally":true,"other":[1,{"a":null}]}`, `{"TITLE":"\u00e9\ud83d\udc4b","hide_globally":null}`}, 150),
			damaged("PUT", "/v1/categories/2003", ownerKey, []string{`{"title":"Blogs","hide_globally":false}`, `{"title":"\u00e9\ud83d\udc4b","hide_globally":true,"other":-1.5e3}`}, 150))},
		{name: "feeds", variables: []string{"HTTP_SERVER_MAX_BODY_SIZE=1", "LOG_LEVEL=debug", "TZ=Asia/Kathmandu"}, prepared: preparedFeeds, exchanges: slices.Concat(changesOfFeeds(),
			damaged("PUT", "/v1/feeds/8003", readerKey, []string{
				`{"title":"a","category_id":7001,"crawler":true,"other":[1,{"a":null}]}`,
				`{"scraper_rules":"a[b='c' i]:not(.d, #e) > *:nth-child(2n+1)","rewrite_rules":"remove(\"a\"), nl2br /* x */ 'c' 0x1p-2","proxy_url":"socks5://a:b@c.example:1"}`,
			}, 300))},
		{name: "a rule as the time zone of the computer", variables: []string{"TZ=UTC-3", "LOG_LEVEL=debug"}, exchanges: []exchange{
			{name: "feed marked as read", request: bare("PUT", "/v1/feeds/8031/mark-all-as-read", travellerKey), differs: ruleZone},
			{name: "feed of a user in an unknown zone", request: get("/v1/feeds/8031", travellerKey), differs: ruleZone},
			{name: "feed of a user in a known one", request: get("/v1/feeds/8021", neighbourKey)},
		}},
		// A limit of 15 MiB, which our program lowers.
		{name: "long settings", prepared: []string{
			"UPDATE users SET last_login_at = '2024-07-01 21:30:00+00' WHERE id = 4",
		}, exchanges: longSettings()},
		// The limit is 1 MiB for both, as in the setting "changes".
		{name: "bodies", variables: []string{"HTTP_SERVER_MAX_BODY_SIZE=1"}, prepared: []string{
			"INSERT INTO api_keys (user_id, token_hash, description) VALUES (4, sha256('key of slow'), 'slow')",
		}, exchanges: slices.Concat(withoutLogin(""), continued(), bodies())},
		// A program only notices this for its next connections.
		{name: "before another time zone of the database", prepared: []string{
			"DO $$BEGIN EXECUTE format('ALTER DATABASE %I SET timezone TO 5', current_database()); END$$",
			// Only Miniflux has made this key.
			"DELETE FROM api_keys WHERE description = 'padded'",
		}},
		{name: "a number as the time zone of the database", exchanges: []exchange{
			{name: "users", request: get("/v1/users", key), differs: numberZone},
			{name: "user", request: get("/v1/users/4", key), differs: numberZone},
			{name: "user by name", request: get("/v1/users/slow", key)},
		}},
		{name: "before the usual time zone of the database", prepared: []string{
			"DO $$BEGIN EXECUTE format('ALTER DATABASE %I RESET timezone', current_database()); END$$",
		}},
		{name: "unknown time zone", variables: []string{"TZ=America/New_York"}, prepared: []string{"UPDATE users SET timezone = 'Nowhere/City' WHERE id = 1"}, exchanges: []exchange{
			{name: "user", request: get("/v1/users/4", key), differs: ownZone},
			{name: "a known one again", request: send("PUT", "/v1/users/1", `{"timezone":"Asia/Kathmandu"}`, key)},
			{name: "user in the known one", request: get("/v1/users/4", key)},
		}},
		{name: "feeds from summers after the years that Blood counts", variables: []string{"TZ=Europe/Berlin"}, prepared: []string{
			"UPDATE users SET timezone = '<+03>-03' WHERE id = 1101",
			"UPDATE feeds SET checked_at = '9999-06-01 01:00:00+00', next_check_at = '2255-07-01 01:00:00+00' WHERE id = 8014",
			"UPDATE feeds SET checked_at = '2300-10-28 00:59:59+00', next_check_at = '2300-10-28 01:00:00+00' WHERE id = 8013",
		}, exchanges: []exchange{
			{name: "the last year", request: get("/v1/feeds/8014", readerKey)}, {name: "the end of a summer", request: get("/v1/feeds/8013", readerKey)},
		}},
		{name: "base path", variables: []string{"BASE_URL=https://example.org/mini/flux/"}, exchanges: append([]exchange{
			{name: "healthcheck", request: get("/mini/flux/healthcheck")},
			{name: "healthcheck at the root", request: get("/healthcheck")},
			{name: "liveness", request: get("/liveness")},
			{name: "liveness below", request: get("/mini/flux/liveness"), differs: webPages},
			{name: "API", request: get("/mini/flux/v1/me", key)},
			{name: "API at the root", request: get("/v1/me", key)},
			{name: "body", request: send("POST", "/mini/flux/v1/api-keys", `{"description":""}`, key)},
			{name: "long body", request: send("POST", "/mini/flux/v1/api-keys", strings.Repeat(" ", 1<<20), key)},
			{name: "long body for another base", request: send("POST", "/other/base/v1/api-keys", strings.Repeat(" ", 1<<20), key)},
			{name: "long body for an escaped path", request: send("POST", "/mini/flux/v1/api%2Dkeys", strings.Repeat(" ", 1<<20), key)},
			{name: "user by name", request: get("/mini/flux/v1/users/nobody", key)},
			{name: "user by id", request: get("/mini/flux/v1/users/1", key)},
			{name: "change of a user", request: send("PUT", "/mini/flux/v1/users/1", `{"theme":"light_serif"}`, key)},
			{name: "API without a slash", request: get("/mini/flux/v1?a=b")},
			{name: "base without a slash", request: get("/mini/flux?a=b")},
			{name: "part of the base", request: get("/mini/")},
			{name: "longer name", request: get("/mini/fluxx/v1/me", key)},
			{name: "escaped base", request: get("/mini/fl%75x/v1/me", key)},
			{name: "escaped rest", request: get("/mini/flux/v1/m%65", key)},
			{name: "two slashes", request: get("/mini//flux/v1/me", key)},
			{name: "dots", request: get("/mini/flux/../flux/v1/me", key)},
		}, withoutLogin("/mini/flux")...)},
		{name: "maintenance", variables: []string{"MAINTENANCE_MODE=1"}, exchanges: []exchange{
			{name: "API", request: get("/v1/me")}, {name: "nothing", request: get("/nothing")}, {name: "HEAD", request: bare("HEAD", "/v1/me")},
			{name: "healthcheck", request: get("/healthcheck")}, {name: "readyz", request: get("/readyz")}, {name: "two slashes", request: get("//v1/me")},
		}},
		{name: "maintenance in own words", variables: []string{"MAINTENANCE_MODE=1", "MAINTENANCE_MESSAGE=<h1>Back soon é</h1>"}, exchanges: []exchange{
			{name: "API", request: get("/v1/me")}, {name: "POST", request: bare("POST", "/v1/me")},
		}},
		{name: "no API", variables: []string{"DISABLE_API=1"}, exchanges: []exchange{
			{name: "healthcheck", request: get("/healthcheck")},
			{name: "API", request: get("/v1/me", key), differs: webPages},
		}},
		{name: "no passwords", variables: []string{"DISABLE_LOCAL_AUTH=1", "WEBAUTHN=1"}, exchanges: []exchange{
			{name: "password", request: get("/v1/me", password)}, {name: "key", request: get("/v1/me", key)}, {name: "nothing", request: get("/v1/me")},
			{name: "POST from a browser", request: bare("POST", "/v1/me", password, "Origin: null")},
		}},
		{name: "odd base path", variables: []string{"BASE_URL=https://example.org/é|b(c%61"}, exchanges: []exchange{
			{name: "API", request: get("/%C3%A9%7Cb(ca/v1/me", key)},
			{name: "API without a slash", request: get("/%C3%A9%7Cb(ca/v1", key)},
			{name: "long body", request: send("POST", "/%C3%A9%7Cb(ca/v1/api-keys", strings.Repeat(" ", 1<<20), key)},
			{name: "API with other escapes", request: get("/%c3%a9%7Cb(ca/v1/me", key)},
			{name: "escaped rest", request: get("/%C3%A9%7Cb(ca/v1/m%65", key)},
			{name: "escaped bracket", request: get("/%C3%A9%7Cb%28ca/v1/me", key)},
			{name: "base without a slash", request: get("/%C3%A9%7Cb(ca?a=b")},
			{name: "base without a slash and other escapes", request: get("/%C3%A9%7Cb%28ca")},
			{name: "liveness", request: get("/liveness")},
		}},
		{name: "a user with odd letters", variables: []string{"CREATE_ADMIN=1", "ADMIN_USERNAME=x²½Ⅷ٣ß", "ADMIN_PASSWORD=test123"}, exchanges: []exchange{
			{name: "login", request: get("/v1/version", "Authorization: "+basic("x²½Ⅷ٣ß", adminPassword))},
		}},
		{name: "log on the output", variables: []string{"RUN_MIGRATIONS=1", "LOG_FILE=stdout"}, exchanges: []exchange{{name: "nothing", request: get("/v1/me")}}},
		{name: "only errors in the log", variables: []string{"RUN_MIGRATIONS=1", "LOG_LEVEL=error"}, exchanges: []exchange{{name: "nothing", request: get("/v1/me")}}},
		{name: "debug log", variables: []string{"LOG_LEVEL=debug"}, exchanges: []exchange{
			{name: "key", request: get("/v1/me?secret=1", key, agent)}, {name: "password", request: get("/v1/me?secret=1", password, agent)},
			{name: "wrong", request: get("/v1/me", "Authorization: "+basic("a b\"", "x"), agent)}, {name: "liveness", request: get("/liveness")},
		}},
	}
	return slices.Concat(all, server.settings(), server.refreshes())
}

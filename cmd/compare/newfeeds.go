package main

import (
	"bytes"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// contentFeed has entries that the rules for content change: lines, a video, and a comic of a site with a rule of its own.
const contentFeed = `<rss><channel><title>Content</title><link>https://site.example/</link>` +
	`<item><title>Lines</title><link>https://site.example/lines</link><description>first&#10;second &lt;b&gt;bold&lt;/b&gt; &lt;img src="a.png" data-src="b.png"&gt;</description></item>` +
	`<item><title>Video</title><link>https://www.youtube.com/watch?v=0123456789a</link><description>about it</description></item>` +
	`<item><title>Comic</title><link>https://xkcd.com/1/</link><description>&lt;img src="https://xkcd.com/a.png" title="what it says"&gt;</description></item>` +
	`</channel></rss>`

// feedServer has the feeds that both programs fetch when they are asked to add one. It is also their proxy for every other
// server, so that no request leaves this computer, and answers then that there is nothing.
type feedServer struct {
	plain, secure *httptest.Server
	names         []string
	// dropping ends every connection, in the way that drop says.
	dropping net.Listener
	drop     atomic.Int64
	// connections counts who connects to one of the two.
	connections atomic.Int64
	// manyRead counts how often a program has read the feed with many entries.
	manyRead atomic.Int64
	// told is what the addresses answer whose content changes.
	told atomic.Pointer[told]
	// stop ends the answers that would never end.
	stop chan struct{}
}

func (f *feedServer) close() {
	close(f.stop)
	f.plain.Close()
	f.secure.Close()
	f.dropping.Close()
}

// Ways to end a connection.
const (
	dropAtOnce = iota
	dropAfterRequest
	// dropInRecord is in the middle of the start of an answer over TLS.
	dropInRecord
	dropByReset
)

func (f *feedServer) dropAll() {
	for {
		accepted, err := f.dropping.Accept()
		if err != nil {
			return
		}
		connection := accepted.(*net.TCPConn)
		go func() {
			defer connection.Close()
			connection.SetDeadline(time.Now().Add(patience))
			way := f.drop.Load()
			if way != dropAtOnce {
				connection.Read(make([]byte, 64*1024))
			}
			switch way {
			case dropInRecord:
				connection.Write([]byte{22, 3, 3})
			case dropByReset:
				connection.SetLinger(0)
				return
			}
			// The client would get a reset, and not the end, if there were something from it that nobody reads.
			connection.CloseWrite()
			io.Copy(io.Discard, connection)
		}()
	}
}

// at returns the address of a path on the server.
func (f *feedServer) at(path string) string { return f.plain.URL + path }

// other returns the same address with another name for this computer.
func (f *feedServer) other(path string) string {
	return strings.Replace(f.at(path), "127.0.0.1", "localhost", 1)
}

const (
	mebibyte     = 1 << 20
	largestFeed  = 2 * mebibyte
	feedPassword = "a b:c"
	feedCookie   = "session=1; other=\"2\""
)

// malformedAddress is one that the HTTP client of Blood does not understand. The values in it must not be seen.
const malformedAddress = "http://ada:hidden@127.1/f?token=hidden"

// fullFeed has what an entry can hold, and texts that are longer than the part that can be searched.
func fullFeed() string {
	item := func(content string) string { return "<item>" + content + "</item>" }
	text := func(size int, word string) string { return strings.Repeat(word, size/len(word)+1)[:size] }
	return `<?xml version="1.0"?><rss version="2.0" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:content="http://purl.org/rss/1.0/modules/content/"><channel>
<title>Everything &amp; more</title><link>/site</link><description>About &lt;b&gt;it&lt;/b&gt;</description><language>de-AT</language>` +
		item(`<title>With files</title><link>/1?utm_source=feed</link><guid>1</guid><pubDate>Sat, 02 Jan 2021 03:04:05 +0100</pubDate><category>b</category><category>a, "c"</category><category>b</category><comments>/1#comments</comments><dc:creator>Ada "the first" \ Lovelace</dc:creator>
<enclosure url="https://files.example/a.mp3" length="5" type="audio/mpeg"/><enclosure url=" https://files.example/a.mp3 " length="7" type="audio/mpeg"/><enclosure url="" length="5" type="audio/mpeg"/><enclosure url="/b.ogg" length="-1" type=""/><description>&lt;script&gt;bad()&lt;/script&gt;&lt;p onclick="bad()"&gt;The &lt;a href="2"&gt;second&lt;/a&gt; entry&lt;/p&gt;</description>`) +
		item(`<title>The same again</title><link>/other</link><guid>1</guid>`) +
		item(`<title>No date</title><link>/3</link>`) +
		item(`<title>Year one</title><link>/4</link><pubDate>Mon, 01 Jan 0001 00:00:00 GMT</pubDate>`) +
		item(`<title>Year two</title><link>/5</link><pubDate>Tue, 01 Jan 0002 00:00:00 +0100</pubDate>`) +
		item(`<title>Advert</title><link>/advert</link><category>ads</category>`) +
		item(`<link>/untitled</link><description>Only &lt;i&gt;content&lt;/i&gt;</description>`) +
		item(`<title>`+text(200_000, "title ")+`</title><link>/long-title</link>`) +
		item(`<title>`+text(199_998, "title ")+`éé</title><link>/long-title-2</link>`) +
		item(`<title>Long content</title><link>/long</link><content:encoded>`+text(500_010, "words of a text ")+`</content:encoded>`) +
		item(`<title>Long content with letters of two bytes</title><link>/long-2</link><content:encoded>a`+strings.Repeat("é ", 166_700)+`</content:encoded>`) +
		`</channel></rss>`
}

// serveFeeds starts the server on this port, and one with a certificate that nobody knows on the next one. The one after that
// has a server that ends every connection before it answers.
func serveFeeds(port int) (*feedServer, error) {
	f := &feedServer{stop: make(chan struct{})}
	files, err := filesOfSamples()
	if err != nil {
		return nil, err
	}
	feeds := map[string][]byte{}
	for _, file := range files {
		if feeds[filepath.Base(file)], err = os.ReadFile(file); err != nil {
			return nil, err
		}
	}
	addDamaged(feeds, 6, 1)
	for name, content := range feeds {
		// Atom 0.3 can have bytes in it that are no UTF-8. Only our program can store them, and then the two databases are not
		// the same any more.
		if !bytes.Contains(content, []byte(`mode="base64"`)) {
			f.names = append(f.names, name)
		}
	}
	slices.Sort(f.names)
	host := fmt.Sprintf("127.0.0.1:%d", port)
	mux := routes(host, feeds)
	f.addPages(mux)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if name, _, _ := strings.Cut(r.Host, ":"); r.Method == http.MethodConnect || name != "127.0.0.1" && name != "localhost" {
			http.Error(w, "there is nothing behind this proxy", http.StatusBadGateway)
			return
		}
		mux.ServeHTTP(w, r)
	})
	start := func(port int, start func(*httptest.Server)) (*httptest.Server, error) {
		listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
		if err != nil {
			return nil, err
		}
		server := httptest.NewUnstartedServer(handler)
		server.Listener.Close()
		server.Listener = listener
		// A client that does not know the certificate is no news.
		server.Config.ErrorLog = log.New(new(bytes.Buffer), "", 0)
		start(server)
		// The server counts them for itself with the same function.
		states := server.Config.ConnState
		server.Config.ConnState = func(connection net.Conn, state http.ConnState) {
			if state == http.StateNew {
				f.connections.Add(1)
			}
			states(connection, state)
		}
		return server, nil
	}
	if f.plain, err = start(port, (*httptest.Server).Start); err != nil {
		return nil, err
	}
	if f.secure, err = start(port+1, (*httptest.Server).StartTLS); err != nil {
		f.plain.Close()
		return nil, err
	}
	if f.dropping, err = net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port+2)); err != nil {
		f.plain.Close()
		f.secure.Close()
		return nil, err
	}
	go f.dropAll()
	return f, nil
}

func (f *feedServer) addPages(mux *http.ServeMux) {
	page := func(path string, handler http.HandlerFunc) { mux.HandleFunc("/new/"+path, handler) }
	page("told/", func(w http.ResponseWriter, r *http.Request) { f.told.Load().ServeHTTP(w, r) })
	full := []byte(fullFeed())
	page("full", func(w http.ResponseWriter, _ *http.Request) { w.Write(full) })
	// Gives what the request says back as the title, which then is in the database.
	page("echo", func(w http.ResponseWriter, r *http.Request) {
		// The programs do not escape the same characters in a query.
		title := r.URL.EscapedPath()
		if query, err := url.QueryUnescape(r.URL.RawQuery); err != nil {
			title = r.RequestURI
		} else if query != "" {
			title += "?" + query
		}
		for _, name := range []string{"Accept", "Authorization", "Cookie", "Referer", "If-None-Match", "If-Modified-Since", "Cache-Control"} {
			title += fmt.Sprintf(" %s=%q", name, r.Header.Values(name))
		}
		// Each program names itself if nobody gives it another name.
		if agent := r.UserAgent(); !strings.HasPrefix(agent, "Mozilla/5.0 (compatible; ") {
			title += fmt.Sprintf(" User-Agent=%q", agent)
		}
		fmt.Fprintf(w, "<rss><channel><title>%s</title><link>/site</link></channel></rss>", html.EscapeString(title))
	})
	page("go", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", r.URL.Query().Get("to"))
		w.WriteHeader(http.StatusFound)
	})
	page("go-with-password/{path...}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "http://ada:hidden@"+r.Host+"/"+r.PathValue("path"))
		w.WriteHeader(http.StatusFound)
	})
	page("go-to-malformed", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", malformedAddress)
		w.WriteHeader(http.StatusFound)
	})
	many := []byte("<rss><channel><title>many</title>" + strings.Repeat("<item><description>"+strings.Repeat("xy yx y xx ", 60)+"</description></item>", 4500) + "</channel></rss>")
	page("many", func(w http.ResponseWriter, _ *http.Request) {
		w.Write(many)
		f.manyRead.Add(1)
	})
	repeated := []byte(`<feed xmlns="http://www.w3.org/2005/Atom"><title>repeated</title><author><name>` + strings.Repeat("x", 900_000) + "</name></author>" + strings.Repeat("<entry/>", 200) + "</feed>")
	page("repeated", func(w http.ResponseWriter, _ *http.Request) { w.Write(repeated) })
	page("independent/{format}", func(w http.ResponseWriter, r *http.Request) { w.Write(independentFeed(r.PathValue("format"))) })
	page("links/{format}/{site}", func(w http.ResponseWriter, r *http.Request) {
		at, _ := strconv.Atoi(r.PathValue("site"))
		io.WriteString(w, feedWithLinks(r.PathValue("format"), linkedSites[at]))
	})
	page("parts/{format}", func(w http.ResponseWriter, r *http.Request) { w.Write(feedInParts(r.PathValue("format"), "title")) })
	page("signed-in", func(w http.ResponseWriter, r *http.Request) {
		if name, password, _ := r.BasicAuth(); name != "ada" || password != feedPassword {
			w.Header().Set("WWW-Authenticate", "Basic realm=feeds")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Write([]byte(shortFeed))
	})
	page("cached", func(w http.ResponseWriter, r *http.Request) {
		for name, values := range r.URL.Query() {
			w.Header()[http.CanonicalHeaderKey(name)] = values
		}
		w.Write([]byte(shortFeed))
	})
	page("challenge", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=UTF-8")
		w.Header().Set("Cf-Mitigated", "challenge")
		w.WriteHeader(http.StatusForbidden)
	})
	page("status/{code}", func(w http.ResponseWriter, r *http.Request) {
		var code int
		fmt.Sscan(r.PathValue("code"), &code)
		w.Header().Set("Retry-After", "120")
		w.WriteHeader(code)
		w.Write([]byte(shortFeed))
	})
	page("half", func(w http.ResponseWriter, _ *http.Request) {
		if connection, _, err := http.NewResponseController(w).Hijack(); err == nil {
			connection.Write([]byte("HTTP/1.1 200 OK\r\nContent-"))
			connection.Close()
		}
	})
	page("text/{text...}", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(r.PathValue("text"))) })
	// Answers only after every client has gone.
	page("silent", func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-f.stop:
		}
	})
	page("endless", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("<rss><channel>"))
		for {
			if _, err := w.Write([]byte(" ")); err != nil {
				return
			}
			http.NewResponseController(w).Flush()
			select {
			case <-r.Context().Done():
				return
			case <-f.stop:
				return
			case <-time.After(20 * time.Millisecond):
			}
		}
	})
	for _, size := range []int{largestFeed, largestFeed + 1} {
		content := append([]byte(shortFeed), bytes.Repeat([]byte(" "), size-len(shortFeed))...)
		page(fmt.Sprintf("plain/%d", size), func(w http.ResponseWriter, _ *http.Request) { w.Write(content) })
		packed := compressed(content)
		page(fmt.Sprintf("gzip/%d", size), func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Encoding", "gzip")
			w.Write(packed)
		})
	}
	page("flood", func(w http.ResponseWriter, _ *http.Request) {
		// The program has to go away before this is over.
		for range 1024 {
			if _, err := w.Write(bytes.Repeat([]byte(" "), mebibyte)); err != nil {
				return
			}
		}
	})
}

// preparedNewFeeds has one user for most of the requests, and one with other settings. The third has no category.
var preparedNewFeeds = []string{
	"DELETE FROM users WHERE id > 1100",
	`INSERT INTO users (id, username, password, block_filter_entry_rules, show_reading_time, open_external_links_in_new_tab) VALUES (1201, 'adder', '', '', true, true), (1202, 'chooser', '', 'EntryTitle=(?i)^advert', false, false), (1203, 'loner', '', '', true, true)`,
	`INSERT INTO api_keys (id, user_id, token_hash, description) VALUES (1201, 1201, sha256('key of the adder'), ''), (1202, 1202, sha256('key of the chooser'), ''), (1203, 1203, sha256('key of the loner'), '')`,
	"INSERT INTO categories (id, user_id, title) VALUES (7201, 1201, 'b'), (7202, 1201, 'a'), (7211, 1202, 'All')",
	`INSERT INTO feeds (id, user_id, category_id, title, feed_url, site_url, checked_at, next_check_at) VALUES (8201, 1201, 7201, 'known', 'https://known.example/', '', '2025-07-02', '2025-07-02')`,
	// The same numbers for the same feeds in both databases, whatever was before.
	"SELECT setval('feeds_id_seq', 9000), setval('entries_id_seq', 900000), setval('enclosures_id_seq', 90000)",
}

const adderKey, chooserKey, lonerKey = "X-Auth-Token: key of the adder", "X-Auth-Token: key of the chooser", "X-Auth-Token: key of the loner"

// settings returns the requests for new feeds, in the environments that matter for them.
func (f *feedServer) settings() []setting {
	environment := func(more ...string) []string {
		return append([]string{
			"LOG_LEVEL=debug", "FETCHER_ALLOW_PRIVATE_NETWORKS=1", "FETCHER_ALLOW_PRIVATE_FEED_PROXY=1", "HTTP_CLIENT_TIMEOUT=2", "HTTP_CLIENT_MAX_BODY_SIZE=2",
			"HTTP_PROXY=" + f.plain.URL, "HTTPS_PROXY=" + f.plain.URL,
		}, more...)
	}
	one := func(name, body, differs string) exchange {
		return exchange{name: name, request: send("POST", "/v1/feeds", body, adderKey), differs: differs}
	}
	address := func(address string) string { return `{"feed_url":` + inJSON(address) + `}` }
	again := preparedNewFeeds
	var inParts []exchange
	for _, format := range formats {
		inParts = append(inParts, one(format, address(f.at("/new/parts/"+url.PathEscape(format))), ""))
	}
	return []setting{
		{name: "new feeds", variables: environment(), prepared: again, exchanges: f.newFeeds()},
		{name: "new feeds from samples", variables: environment(), prepared: again, exchanges: f.samples()},
		{name: "new feeds without private networks", variables: environment("FETCHER_ALLOW_PRIVATE_NETWORKS=0"), prepared: again, exchanges: []exchange{
			one("this computer", address(f.at("/short-feed")), deadServer), one("its name", address(f.other("/short-feed")), deadServer), one("IPv6", address("http://[::1]:1/"), deadServer),
		}},
		{name: "new feeds with an own name", variables: environment("HTTP_CLIENT_USER_AGENT=reader é"), prepared: again, exchanges: []exchange{
			one("of the program", address(f.at("/new/echo")), ""), one("of the feed", `{"feed_url":`+inJSON(f.at("/new/echo?2"))+`,"user_agent":"my reader"}`, ""),
		}},
		// The proxy finds nothing, so neither program has a new feed.
		{name: "new feeds over a proxy of the application", variables: environment("HTTP_CLIENT_PROXY=" + f.plain.URL), prepared: again, exchanges: []exchange{
			one("asked for", `{"feed_url":"http://feeds.example/1","fetch_via_proxy":true}`, needsProxy), one("not asked for", address(f.at("/short-feed")), ""),
		}},
		{name: "new feeds with videos", variables: environment("YOUTUBE_EMBED_URL_OVERRIDE=https://player.example/v/", "INVIDIOUS_INSTANCE=invidious.example"), prepared: again, exchanges: []exchange{
			one("own player", `{"feed_url":`+inJSON(f.at("/new/text/"+url.PathEscape(contentFeed)+"?1"))+`,"rewrite_rules":"add_youtube_video"}`, ""),
			one("own server of Invidious", `{"feed_url":`+inJSON(f.at("/new/text/"+url.PathEscape(contentFeed)+"?2"))+`,"rewrite_rules":"add_youtube_video_using_invidious_player"}`, ""),
		}},
		{name: "new feeds in parts", variables: environment("HTTP_CLIENT_MAX_BODY_SIZE=15"), prepared: again, exchanges: inParts},
		// The rule keeps every entry out of the database.
		{name: "new feed with a long author", variables: environment(), prepared: again, exchanges: []exchange{
			one("in many entries", `{"feed_url":`+inJSON(f.at("/new/repeated"))+`,"block_filter_entry_rules":"EntryTitle=."}`, repetitive),
		}},
		{name: "new feeds with long texts that no entry takes", variables: environment("HTTP_CLIENT_MAX_BODY_SIZE=15"), prepared: again, exchanges: []exchange{
			one("RSS", `{"feed_url":`+inJSON(f.at("/new/independent/RSS"))+`,"block_filter_entry_rules":"EntryTitle=."}`, ""),
			one("Atom", `{"feed_url":`+inJSON(f.at("/new/independent/Atom"))+`,"block_filter_entry_rules":"EntryTitle=^Title 1"}`, ""),
		}},
		{name: "new feeds over many proxies", variables: environment("HTTP_CLIENT_PROXIES=" + f.plain.URL + "," + f.plain.URL + "/2"), prepared: again, exchanges: []exchange{
			one("first", address("http://feeds.example/1"), needsProxy), one("second", address("http://feeds.example/2"), needsProxy),
		}},
	}
}

func (f *feedServer) newFeeds() []exchange {
	var out []exchange
	add := func(name, body string) {
		out = append(out, exchange{name: name, request: send("POST", "/v1/feeds", body, adderKey)})
	}
	odd := func(name, body, why string) {
		out = append(out, exchange{name: name, request: send("POST", "/v1/feeds", body, adderKey), differs: why})
	}
	with := func(path, more string) string { return `{"feed_url":` + inJSON(f.at(path)) + more + `}` }
	to := func(target string) string { return "/new/go?to=" + url.QueryEscape(target) }

	out = append(out, exchange{name: "no login", request: send("POST", "/v1/feeds", "{}")})
	out = append(out, exchange{name: "another type", request: sendAs("text/plain", "POST", "/v1/feeds", "{}", adderKey)})
	out = append(out, exchange{name: "a user without a category", request: send("POST", "/v1/feeds", with("/short-feed", ""), lonerKey)})
	for at, body := range []string{
		`{}`, `null`, `[]`, ``, `{`, `{"feed_url":1}`, `{"feed_url":null}`, `{"feed_url":"","category_id":7201}`, `{"category_id":7201}`, `{"feed_url":"https://new.example/","category_id":-1}`,
		`{"feed_url":"invalid"}`, `{"feed_url":"/path"}`, `{"feed_url":"ftp://new.example/"}`, `{"feed_url":"http://"}`, `{"feed_url":"http://a b/"}`, `{"feed_url":"http://new.example:port/"}`, `{"feed_url":"javascript:1"}`,
		`{"feed_url":"https://known.example/"}`, `{"feed_url":"https://known.example/","category_id":1}`, `{"feed_url":"https://new.example/","category_id":1}`, `{"feed_url":"https://new.example/","category_id":7211}`,
		`{"feed_url":"https://new.example/","category_id":99999}`, `{"feed_url":"https://new.example/","category_id":"7201"}`, `{"feed_url":"https://new.example/","category_id":1.5}`, `{"feed_url":"https://new.example/","crawler":"yes"}`,
		`{"feed_url":"https://new.example/","title":1,"blocklist_rules":"("}`, `{"feed_url":"https://new.example/","keeplist_rules":"["}`, `{"feed_url":"https://new.example/","urlrewrite_rules":"x"}`,
		`{"feed_url":"https://new.example/","block_filter_entry_rules":"x"}`, `{"feed_url":"https://new.example/","keep_filter_entry_rules":"EntryDate=x"}`, `{"feed_url":"https://new.example/","rewrite_rules":"nothing"}`,
		`{"feed_url":"https://new.example/","scraper_rules":"a["}`, `{"feed_url":"https://new.example/","proxy_url":"proxy.example"}`,
		`{"feed_url":"https://new.example/","proxy_url":"x","scraper_rules":"a[","rewrite_rules":"x","keep_filter_entry_rules":"x","block_filter_entry_rules":"x","urlrewrite_rules":"x"}`,
		`{"feed_url":"https://new.example/","proxy_url":"x","scraper_rules":"a[","rewrite_rules":"x","keep_filter_entry_rules":"x"}`, `{"feed_url":"https://new.example/","proxy_url":"x","scraper_rules":"a["}`,
	} {
		add(fmt.Sprintf("mistake %d", at), body)
	}

	add("the first category", with("/short-feed", ""))
	add("the same again", with("/short-feed", ""))
	add("the same again, before the category", with("/short-feed", `,"category_id":1`))
	out = append(out, exchange{name: "the same of somebody else", request: send("POST", "/v1/feeds", with("/short-feed", ""), chooserKey)})
	add("another address for the same", with("/short-feed?", ""))
	add("a redirect to a known one", with(to("/short-feed"), ""))
	add("a redirect to a new one", with(to("/new/echo?moved=1"), `,"category_id":7201`))
	add("the address before the redirect again", with(to("/new/echo?moved=1"), ""))
	add("everything", with("/new/full", `,"category_id":7201`))
	out = append(out, exchange{name: "everything for somebody with other settings", request: send("POST", "/v1/feeds", with("/new/full", ""), chooserKey)})
	out = append(out, exchange{name: "the new feeds", request: get("/v1/categories/7202/feeds", adderKey), hasTies: true})

	secrets := `,"username":"ada","password":"` + feedPassword + `","cookie":` + inJSON(feedCookie)
	add("no password", with("/new/signed-in", ""))
	add("a wrong password", with("/new/signed-in", `,"username":"ada","password":"secret"`))
	add("only a name", with("/new/signed-in", `,"username":"ada"`))
	add("the right password", with("/new/signed-in", secrets))
	add("the password in the address", `{"feed_url":`+inJSON(strings.Replace(f.at("/new/signed-in"), "//", "//ada:a%20b%3Ac@", 1))+`}`)
	add("a password in the address, and one next to it", `{"feed_url":`+inJSON(strings.Replace(f.at("/new/echo?two"), "//", "//ada:in-the-address@", 1))+secrets+`}`)
	add("a failure with secrets in the address", `{"feed_url":`+inJSON(strings.Replace(f.at("/new/status/404?token=1&key=2&a=3"), "//", "//ada:in-the-address@", 1))+`}`)
	add("secrets", with("/new/echo?secrets", secrets))
	for at, target := range []string{f.at("/new/echo"), f.other("/new/echo"), f.other(to(f.at("/new/echo"))), f.at(to(f.other("/new/echo"))), strings.Replace(f.at("/new/echo"), "//", "//eve:x@", 1)} {
		add(fmt.Sprintf("secrets after redirect %d", at), with(to(target)+fmt.Sprintf("%%26at%%3D%d", at), secrets))
	}
	add("own user agent", with("/new/echo?agent", `,"user_agent":"my reader/1.0"`))
	add("spaces around a header", with("/new/echo?spaces", `,"user_agent":" my reader\t ","cookie":"\t a=b "`))
	add("only spaces in a header", with("/new/echo?only-spaces", `,"user_agent":" ","cookie":" "`))
	add("a header that is none", with("/new/echo?header", `,"user_agent":"a\nb"`))

	odd("own proxy", `{"feed_url":"http://feeds.example/1","proxy_url":`+inJSON(f.plain.URL)+`}`, needsProxy)
	add("the proxy of the application, which has none", with("/new/echo?proxy", `,"fetch_via_proxy":true`))
	odd("the proxy of the environment", `{"feed_url":"http://feeds.example/1"}`, needsProxy)
	odd("the proxy of the environment after a redirect", with(to("http://feeds.example/2"), ""), needsProxy)
	secure := f.secure.URL + "/new/status/404"
	odd("unknown certificate", `{"feed_url":`+inJSON(secure)+`}`, deadServer)
	odd("unknown certificate, allowed", `{"feed_url":`+inJSON(secure)+`,"allow_self_signed_certificates":true}`, ownAuthority)
	for _, name := range []string{"crawler", "ignore_entry_updates", "disabled", "no_media_player", "ignore_http_cache", "allow_self_signed_certificates", "hide_globally", "disable_http2"} {
		// The entries have addresses that lead nowhere, and the crawler is not written yet.
		path := "/short-feed?" + name
		if name == "crawler" {
			path = "/new/echo?" + name
		}
		add(name, with(path, `,"`+name+`":true`))
		add(name+" off", with(path+"=off", `,"`+name+`":false`))
	}
	add("rules that change nothing yet", with("/new/echo?rules", `,"scraper_rules":"article p"`))
	for _, rules := range []string{"", "nl2br", `remove("b"), add_dynamic_image`, `replace("first"|"<script>x</script>1st")|`, "add_youtube_video_using_invidious_player", "add_youtube_video", "no_such_rule, nl2br", `remove("b"`} {
		add("rules for content: "+rules, with("/new/text/"+url.PathEscape(contentFeed)+"?"+url.QueryEscape(rules), `,"rewrite_rules":`+inJSON(rules)))
	}
	for _, format := range formats {
		for at, site := range linkedSites {
			add(format+" with links to "+site, with(fmt.Sprintf("/new/links/%s/%d", url.PathEscape(format), at), ""))
		}
	}
	add("rules for entries", with("/new/full?rules", `,"blocklist_rules":"(?i)year","urlrewrite_rules":"rewrite(\"^(.*)/other$\"|\"$1/rewritten\")","block_filter_entry_rules":"EntryTag=^ads$","keep_filter_entry_rules":""`))
	add("rules that keep entries", with("/new/full?keep", `,"keeplist_rules":"With","keep_filter_entry_rules":"EntryTitle=^With\nEntryURL=untitled"`))
	add("a rule that keeps nothing", with("/new/full?nothing", `,"keep_filter_entry_rules":"EntryTitle=^Nobody$"`))

	for _, headers := range []string{
		"", `ETag="a"&Last-Modified=Sat, 02 Jan 2021 03:04:05 GMT`, `ETag="a"&Last-Modified=yesterday&Expires=0`, `ETag="a"&Expires=1`, `ETag="a"&Expires=`, `ETag=W/"é"`, "ETag=a&ETag=b", "ETag=%FF&Expires=0",
	} {
		values, _ := url.ParseQuery(headers)
		for _, ignores := range []string{"true", "false"} {
			add("cached with "+headers+", ignored: "+ignores, with("/new/cached?"+values.Encode()+"&ignored="+ignores, `,"ignore_http_cache":`+ignores))
		}
	}

	for _, header := range []string{"ETag=%22%FF%22", "Last-Modified=caf%E9"} {
		odd("cached with "+header, with("/new/cached?"+header, ""), serverError)
	}
	add("another one after those that could not be stored", with("/short-feed?after", ""))

	for _, code := range []int{400, 401, 403, 404, 405, 410, 418, 429, 500, 501, 502, 503, 504, 599} {
		add(fmt.Sprintf("status %d", code), with(fmt.Sprintf("/new/status/%d", code), ""))
	}
	add("status 203", with("/new/status/203", ""))
	add("a challenge", with("/new/challenge", ""))
	for _, path := range []string{"/empty", "/status/204", "/status/304", "/redirect-nowhere", "/redirect-empty", "/redirects/9"} {
		add(path, with(path, ""))
	}
	for _, path := range []string{"/redirects/10", "/redirect-loop", "/hang-up"} {
		out = append(out, exchange{name: path, request: send("POST", "/v1/feeds", with(path, ""), adderKey), allows: deadServer})
	}
	odd("nobody there", `{"feed_url":"http://127.0.0.1:1/"}`, deadServer)
	odd("an empty port", `{"feed_url":"http://127.0.0.1:/new"}`, deadServer)
	for _, text := range []string{"no feed", "<html><body>no feed</body></html>", "  ", "<rss>", "<feed>", "{", "{}", "{\"version\":\"https://jsonfeed.org/version/1.1\",\"title\":\"T\",\"items\":[]}", "<rss><channel></channel></rss>", "<feed version=\"0.3\"><title>T</title></feed>", "<feed version=\"0.3\"><title>T</feed>", "<?xml version=\"1.0\" encoding=\"nothing\"?><rss></rss>"} {
		out = append(out, exchange{name: fmt.Sprintf("the text %q", text), request: send("POST", "/v1/feeds", with("/new/text/"+url.PathEscape(text), ""), adderKey), allows: brokenFeed})
	}
	for _, path := range []string{"/gzip", "/gzip-name", "/gzip-list", "/brotli", fmt.Sprintf("/new/plain/%d", largestFeed), fmt.Sprintf("/new/plain/%d", largestFeed+1), fmt.Sprintf("/new/gzip/%d", largestFeed), fmt.Sprintf("/new/gzip/%d", largestFeed+1), "/gzip-bomb", "/new/flood"} {
		add(path, with(path, ""))
	}
	for _, path := range []string{"/gzip-broken", "/brotli-broken", "/gzip-tail", "/brotli-tail", "/plain-as-gzip", "/cut-off"} {
		out = append(out, exchange{name: path, request: send("POST", "/v1/feeds", with(path, ""), adderKey), allows: brokenBody})
	}
	for _, path := range []string{"/new/silent", to("/new/silent")} {
		out = append(out, exchange{name: path, request: send("POST", "/v1/feeds", with(path, ""), adderKey), allows: deadServer})
	}
	out = append(out, exchange{name: "an answer without an end", request: send("POST", "/v1/feeds", with("/new/endless", ""), adderKey), allows: brokenBody})
	for _, broken := range damaged("POST", "/v1/feeds", adderKey, []string{with("/new/echo?damaged", `,"category_id":7201,"crawler":false,"other":[1,{"a":null}]`), with("/short-feed?damaged", secrets)}, 200) {
		// Every address but the one of this computer needs the proxy of the environment.
		switch {
		case !strings.Contains(broken.request, `"http://127.0.0.1:`):
			broken.allows = needsProxy
		case !strings.Contains(broken.request, `"`+f.plain.URL+`/`):
			broken.allows = deadServer
		}
		out = append(out, broken)
	}
	return out
}

// formats are those of feedInParts.
var formats = []string{"RSS", "RDF", "Atom 1.0", "Atom 0.3", "JSON"}

// independentFeed is a feed with a long text, and with many entries that have something of their own in its place.
func independentFeed(format string) []byte {
	start, entry, end, count := "<rss><channel><title>independent</title><link>https://site.example/"+strings.Repeat("long/", 240)+"</link>",
		"<item><title>Title NUMBER</title><link>https://other.example/entries/NUMBER</link></item>", "</channel></rss>", 65_000
	if format == "Atom" {
		start = `<feed xmlns="http://www.w3.org/2005/Atom"><title>independent</title><category term="` + strings.Repeat("x", 1_000_000) + `"/>`
		entry = `<entry><id>NUMBER</id><title>Title NUMBER</title><link href="https://other.example/NUMBER"/><category term="own"/></entry>`
		end, count = "</feed>", 140
	}
	return repeatedFeed(start, entry, end, count)
}

var linkedSites = []string{"https://site.example/a/.././b//./c/../d", "https://ada@site.example/é|/b|?c|d#e|f", "https://site.example/%zz/a", "https://site.example", "mailto:ada@site.example"}

// feedWithLinks is a feed about the site, whose entries have every form of a link in every place for one.
func feedWithLinks(format, site string) string {
	var entries []string
	for at, link := range []string{"", "?a=1", "#", "#a", "/a", "a", "../../a", "../", ".", "a/./b//../c", "//other.example/a/../b", "https://other.example/a/../b|", "mailto:a@b.example", "%zz", "1:2", "é|"} {
		link, title := html.EscapeString(link), ""
		if at%2 == 0 {
			title = "a title"
		}
		switch format {
		case "RSS":
			entries = append(entries, "<item><title>"+title+"</title><link>"+link+"</link></item>", `<item><title>`+title+`</title><enclosure url="`+link+`"/><m:content url="/b"/></item>`,
				`<item><title>`+title+`</title><m:thumbnail url="`+link+`"/><enclosure url="`+link+`"/></item>`)
		case "RDF":
			entries = append(entries, `<item xmlns="http://purl.org/rss/1.0/"><title>`+title+`</title><link>`+link+`</link></item>`)
		case "Atom 1.0":
			entries = append(entries, `<entry><title>`+title+`</title><link href="`+link+`"/></entry>`, `<entry><id>https://other.example/`+link+`</id><m:thumbnail url="`+link+`"/><m:thumbnail url="`+link+`"/><link rel="enclosure" href="`+link+`"/></entry>`)
		case "Atom 0.3":
			entries = append(entries, `<entry><title>`+title+`</title><link href="`+link+`"/></entry>`)
		case "JSON":
			entries = append(entries, `{"title":"`+title+`","url":"`+link+`","external_url":"b"}`, `{"id":"`+strconv.Itoa(at)+`","external_url":"`+link+`","attachments":[{"url":"`+link+`","mime_type":"a/b"}]}`)
		}
	}
	site, all := html.EscapeString(site), strings.Join(entries, "")
	switch format {
	case "RSS":
		return `<rss xmlns:m="http://search.yahoo.com/mrss/"><channel><title>links</title><link>` + site + "</link>" + all + "</channel></rss>"
	case "RDF":
		return `<r:RDF xmlns:r="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><channel><title>links</title><link>` + site + "</link></channel>" + all + "</r:RDF>"
	case "Atom 1.0":
		return `<feed xmlns="http://www.w3.org/2005/Atom" xmlns:m="http://search.yahoo.com/mrss/"><title>links</title><link href="` + site + `"/>` + all + "</feed>"
	case "Atom 0.3":
		return `<feed version="0.3" xmlns="http://purl.org/atom/ns#"><title>links</title><link href="` + site + `"/>` + all + "</feed>"
	}
	// The second list changes what the items of the first one have.
	return `{"title":"links","home_page_url":"` + site + `","items":[{"url":"/a","external_url":"#"},{"url":"a","title":"a title"}],"items":[{"url":""},{"title":""},` + strings.Join(entries, ",") + "]}"
}

// repeatedFeed is a feed that has the entry with each number below count.
func repeatedFeed(start, entry, end string, count int) []byte {
	out := []byte(start)
	for number := range count {
		// Every third entry has the same id as the one before it.
		id := number
		if number%3 == 2 {
			id--
		}
		out = append(out, strings.NewReplacer("ID", strconv.Itoa(id), "NUMBER", strconv.Itoa(number)).Replace(entry)...)
	}
	return append(out, end...)
}

// feedInParts is a feed whose entries get so long with what it says about itself that our program does not keep all of them
// at once. It says all of that only behind its entries.
func feedInParts(format, word string) []byte {
	start, entry, end := "", "", ""
	switch format {
	case "RSS":
		start = "<rss><channel>"
		entry = "<item><guid>ID</guid><link>NUMBER</link><title>WORD NUMBER</title><description>TEXT</description></item>"
		end = "<title>parts</title><link>SITE</link><language>fr</language><managingEditor>Ada</managingEditor><category>b</category><category>a</category><ttl>90</ttl></channel></rss>"
	case "RDF":
		// The address is the only id of an entry.
		start = `<r:RDF xmlns:r="http://www.w3.org/1999/02/22-rdf-syntax-ns#" xmlns:d="http://purl.org/dc/elements/1.1/">`
		entry = "<item><link>ID</link><title>WORD NUMBER</title><description>TEXT</description></item>"
		end = "<channel><title>parts</title><link>SITE</link><d:creator>Ada</d:creator><d:language>fr</d:language></channel></r:RDF>"
	case "Atom 1.0":
		start = `<feed xmlns="http://www.w3.org/2005/Atom" xml:lang="fr">`
		entry = `<entry><id>ID</id><link href="NUMBER"/><title>WORD NUMBER</title><content>TEXT</content></entry>`
		end = `<title>parts</title><link rel="alternate" href="SITE"/><author><name>Ada</name></author><category term="b"/><category term="a"/></feed>`
	case "Atom 0.3":
		start = `<feed version="0.3" xmlns="http://purl.org/atom/ns#" xml:lang="fr">`
		entry = `<entry><id>ID</id><link rel="alternate" href="NUMBER"/><title>WORD NUMBER</title><content>TEXT</content></entry>`
		end = `<title>parts</title><link rel="alternate" href="SITE"/><author><name>Ada</name></author></feed>`
	case "JSON":
		start = `{"version":"https://jsonfeed.org/version/1","items":[{"id":"first"}`
		entry = `,{"id":"ID","url":"NUMBER","title":"WORD NUMBER","content_text":"TEXT"}`
		end = `],"title":"parts","home_page_url":"SITE","language":"fr","authors":[{"name":"Ada"}]}`
	}
	entry = strings.NewReplacer("WORD", word, "TEXT", textInParts).Replace(entry)
	return repeatedFeed(start, entry, strings.Replace(end, "SITE", siteInParts, 1), entriesInParts)
}

var siteInParts, textInParts = "https://site.example/" + strings.Repeat("long/", 14_000), strings.Repeat("some words ", 1000)

const entriesInParts = 900

var largestPart = regexp.MustCompile(`const MAX_PART_BYTES: u64 = (\d+) \* 1024 \* 1024\n`)

// checkParts makes sure that feedInParts is too large for a single part of our program.
func checkParts() error {
	source, err := os.ReadFile("src/handler/reading.blood")
	if err != nil {
		return err
	}
	match := largestPart.FindSubmatch(source)
	if match == nil {
		return errors.New("the size of a part is not in src/handler/reading.blood")
	}
	most, err := strconv.Atoi(string(match[1]))
	if err != nil {
		return err
	}
	// Each entry has the address of the site in its own.
	if size := entriesInParts * (len(siteInParts) + len(textInParts)); size <= most<<20 {
		return fmt.Errorf("the feeds in parts only have %d bytes, and a part up to %d MiB", size, most)
	}
	return nil
}

// samples returns requests for the sample feeds and for damaged copies of them.
func (f *feedServer) samples() []exchange {
	var out []exchange
	random := rand.New(rand.NewPCG(1, 2))
	for _, name := range f.names {
		key := []string{adderKey, chooserKey}[random.IntN(2)]
		out = append(out, exchange{name: name, request: send("POST", "/v1/feeds", `{"feed_url":`+inJSON(f.at("/feeds/"+url.PathEscape(name)))+`}`, key), allows: brokenFeed})
	}
	return out
}

// checkNewFeeds looks at what cannot be seen in one answer of our program.
func checkNewFeeds(s *side, feeds *feedServer) error {
	for _, query := range preparedNewFeeds {
		if _, err := s.store.Exec(query); err != nil {
			return err
		}
	}
	for _, check := range []func(*side, *feedServer) error{checkNoConnections, checkLongRequests, checkLongCalculations, checkHiddenPasswords} {
		if err := check(s, feeds); err != nil {
			return err
		}
	}
	return nil
}

// checkNoConnections makes sure that our program does not connect to this computer if it may not.
func checkNoConnections(s *side, feeds *feedServer) error {
	if err := s.start([]string{"FETCHER_ALLOW_PRIVATE_NETWORKS=0"}); err != nil {
		return err
	}
	before := feeds.connections.Load()
	for _, address := range []string{feeds.at("/short-feed"), feeds.other("/short-feed"), feeds.secure.URL + "/short-feed"} {
		answer, err := s.ask("POST", send("POST", "/v1/feeds", `{"feed_url":`+inJSON(address)+`}`, adderKey))
		if err != nil {
			return err
		}
		if answer.status != http.StatusInternalServerError || !strings.Contains(answer.body, "refusing to access private network host") {
			return fmt.Errorf("%s answers with %d %q to %s", s.name, answer.status, answer.body, address)
		}
	}
	if count := feeds.connections.Load() - before; count > 0 {
		return fmt.Errorf("%s connects to this computer %d times", s.name, count)
	}
	return s.stop()
}

// slowAnswer is more time than a small request needs, also on a slow computer, and less than those that take long.
const slowAnswer = 5 * time.Second

// checkLongRequests keeps all workers for long requests busy, with servers that do not answer and with checks of many
// patterns. Everybody else gets an answer meanwhile, and a user who waits for both leaves room for another one.
func checkLongRequests(s *side, feeds *feedServer) error {
	if err := s.start([]string{"DATABASE_MAX_CONNS=1", "HTTP_CLIENT_TIMEOUT=3", "FETCHER_ALLOW_PRIVATE_NETWORKS=1"}); err != nil {
		return err
	}
	var patterns strings.Builder
	for number := 0; patterns.Len() < 300_000; number++ {
		fmt.Fprintf(&patterns, "EntryTitle=\\pL%d\n", number)
	}
	check := send("PUT", "/v1/feeds/8201", `{"block_filter_entry_rules":`+inJSON(patterns.String())+`,"proxy_url":"x"}`, adderKey)
	type outcome struct {
		kind string
		answer
		err error
	}
	const each = 25
	outcomes := make(chan outcome, 2*each)
	for number := range each {
		go func() {
			request := send("POST", "/v1/feeds", `{"feed_url":`+inJSON(feeds.at(fmt.Sprintf("/new/silent?%d", number)))+`}`, adderKey)
			answer, err := s.ask("POST", request)
			outcomes <- outcome{"feed", answer, err}
		}()
		go func() {
			answer, err := s.ask("PUT", check)
			outcomes <- outcome{"check", answer, err}
		}()
	}
	time.Sleep(pause)
	for _, short := range []struct {
		method, request string
		status          int
	}{
		{"GET", get("/v1/me", "X-Auth-Token: "+apiKey), http.StatusOK},
		{"GET", get("/v1/me", "Authorization: "+basic(adminName, adminPassword)), http.StatusOK},
		{"GET", get("/readiness"), http.StatusOK},
		{"GET", get("/liveness"), http.StatusOK},
		{"POST", send("POST", "/v1/feeds", `{"feed_url":`+inJSON(feeds.at("/short-feed"))+`}`, "X-Auth-Token: wrong"), http.StatusUnauthorized},
		{"POST", send("POST", "/v1/feeds", `{"feed_url":`+inJSON(feeds.at("/short-feed?meanwhile"))+`}`, chooserKey), http.StatusCreated},
	} {
		started := time.Now()
		answer, err := s.ask(short.method, short.request)
		if err != nil {
			return err
		}
		if answer.status != short.status || time.Since(started) > slowAnswer {
			return fmt.Errorf("%s answers with %d after %s while others take long: %.40q", s.name, answer.status, time.Since(started), short.request)
		}
	}
	counts := map[string]int{}
	for range 2 * each {
		found := <-outcomes
		switch {
		case found.err != nil:
			return found.err
		case found.status == http.StatusServiceUnavailable && strings.Contains(found.body, "try again later"):
			counts[found.kind+" refused"]++
		case found.kind == "feed" && found.status == http.StatusInternalServerError && strings.Contains(found.body, "context deadline exceeded"),
			found.kind == "check" && found.status == http.StatusBadRequest && strings.Contains(found.body, "Invalid proxy URL"):
			counts[found.kind]++
		default:
			return fmt.Errorf("%s answers to a long %s with %d %q", s.name, found.kind, found.status, found.body)
		}
	}
	for _, kind := range []string{"feed", "check"} {
		if counts[kind] == 0 || counts[kind+" refused"] == 0 {
			return fmt.Errorf("%s takes no or all long requests of one user: %v", s.name, counts)
		}
	}
	return checkStopWhileFetching(s, feeds)
}

// slowRules take long for each entry of the feed with many.
func slowRules() string {
	var rules strings.Builder
	for number := range 4000 {
		fmt.Fprintf(&rules, "EntryContent=x[xy ]{30}[ab][cd]|q%d\n", number)
	}
	return rules.String()
}

// checkLongCalculations lets one user send more feeds with many entries and rules than can be worked on at once. Somebody
// else still gets a feed at once.
func checkLongCalculations(s *side, feeds *feedServer) error {
	if err := s.start([]string{"FETCHER_ALLOW_PRIVATE_NETWORKS=1"}); err != nil {
		return err
	}
	rules := slowRules()
	// A quarter of the processors can do such work at once.
	each := max(4, runtime.NumCPU()/4+1)
	before := feeds.manyRead.Load()
	done := make(chan error, each)
	for number := range each {
		go func() {
			_, err := s.ask("POST", send("POST", "/v1/feeds", `{"feed_url":`+inJSON(feeds.at(fmt.Sprintf("/new/many?%d", number)))+`,"block_filter_entry_rules":`+inJSON(rules)+`}`, adderKey))
			done <- err
		}()
	}
	// The rules are checked before a feed is read, and take their time for each of its entries after that.
	for deadline := time.Now().Add(patience); feeds.manyRead.Load()-before < int64(each) && time.Now().Before(deadline); {
		time.Sleep(pause / 10)
	}
	time.Sleep(pause)
	started := time.Now()
	short, err := s.ask("POST", send("POST", "/v1/feeds", `{"feed_url":`+inJSON(feeds.at("/short-feed?between"))+`}`, chooserKey))
	took := time.Since(started)
	early := len(done)
	// The long ones would not end for a long time.
	s.kill()
	for range each {
		<-done
	}
	if err != nil {
		return err
	}
	if early > 0 {
		return fmt.Errorf("%s has no long work on %d of %d feeds", s.name, early, each)
	}
	if short.status != http.StatusCreated || took > slowAnswer {
		return fmt.Errorf("%s answers with %d %q after %s while it works on the feeds of somebody else", s.name, short.status, short.body, took)
	}
	return nil
}

// checkStopWhileFetching stops the program while it waits for the server of a feed. The client still gets an answer.
func checkStopWhileFetching(s *side, feeds *feedServer) error {
	type outcome struct {
		answer
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		answer, err := s.ask("POST", send("POST", "/v1/feeds", `{"feed_url":`+inJSON(feeds.at("/new/silent?stop"))+`}`, adderKey))
		done <- outcome{answer, err}
	}()
	time.Sleep(pause)
	if err := s.stop(); err != nil {
		return err
	}
	if last := <-done; last.err != nil || last.status != http.StatusInternalServerError {
		return fmt.Errorf("%s answers with %d %q to a request from before its end: %w", s.name, last.status, last.body, last.err)
	}
	return nil
}

// checkHiddenPasswords lets our program fail in many ways with addresses that have passwords. No answer and no line of the
// log may have one of them.
func checkHiddenPasswords(s *side, feeds *feedServer) error {
	for _, variables := range [][]string{{}, {"HTTP_CLIENT_PROXY=http://ada:hidden@127.0.0.1:1"}, {"HTTP_CLIENT_PROXIES=http://ada:hidden@127.0.0.1:1"}, {"FETCHER_ALLOW_PRIVATE_NETWORKS=0"}} {
		if err := s.start(append([]string{"LOG_LEVEL=debug", "HTTP_CLIENT_TIMEOUT=1", "FETCHER_ALLOW_PRIVATE_NETWORKS=1", "FETCHER_ALLOW_PRIVATE_FEED_PROXY=1"}, variables...)); err != nil {
			return err
		}
		for number, path := range []string{"/new/status/404", "/new/text/no%20feed", "/new/text/%3Crss%3E", "/new/text/%7B", "/empty", "/hang-up", "/new/silent", "/gzip-broken", "", "malformed"} {
			address, redirect := strings.Replace(feeds.at(path), "//", "//ada:hidden@", 1), feeds.at("/new/go-with-password"+path)
			switch path {
			case "":
				address = "http://ada:hidden@127.0.0.1:1/"
			case "malformed":
				address, redirect = malformedAddress, feeds.at("/new/go-to-malformed")
			}
			for _, body := range []string{
				`{"feed_url":` + inJSON(address) + `}`,
				`{"feed_url":` + inJSON(redirect) + `}`,
				`{"feed_url":` + inJSON(address) + `,"fetch_via_proxy":true}`,
				`{"feed_url":` + inJSON(address) + `,"proxy_url":"http://ada:hidden@127.0.0.1:1"}`,
				`{"feed_url":` + inJSON(address) + `,"category_id":1}`,
			} {
				answer, err := s.ask("POST", send("POST", "/v1/feeds", body, adderKey))
				if err != nil {
					return err
				}
				if answer.status < 400 || strings.Contains(answer.body, "hidden") {
					return fmt.Errorf("%s answers with %d %q to address %d", s.name, answer.status, answer.body, number)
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

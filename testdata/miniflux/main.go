// Command miniflux reads a feed with Miniflux's own code and writes it as JSON,
// with the names and the order that miniflux_blood uses. Miniflux keeps this code
// in internal packages, so the command is built inside a checkout of Miniflux.
//
// Without an argument, or with an option of Miniflux such as -migrate, it does what
// Miniflux does. With "migrate-to <version>" it stops at an older version of the
// database. With "entries" it applies rules to entries that are made up. With "contents" it only
// changes their content, without cleaning it. With "trees" it looks for elements in
// documents that are made up.
package main

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
	_ "unsafe" // for go:linkname

	"github.com/andybalholm/cascadia"
	"golang.org/x/net/html"

	"miniflux.app/v2/internal/cli"
	"miniflux.app/v2/internal/config"
	"miniflux.app/v2/internal/database"
	"miniflux.app/v2/internal/model"
	"miniflux.app/v2/internal/reader/fetcher"
	"miniflux.app/v2/internal/reader/parser"
	"miniflux.app/v2/internal/reader/processor"
	"miniflux.app/v2/internal/reader/rewrite"
	"miniflux.app/v2/internal/storage"
)

type enclosure struct {
	URL      string `json:"url"`
	MimeType string `json:"mime_type"`
	Size     int64  `json:"size"`
}

type entry struct {
	Hash        string      `json:"hash"`
	Title       string      `json:"title"`
	URL         string      `json:"url"`
	CommentsURL string      `json:"comments_url"`
	Language    string      `json:"language"`
	PublishedAt string      `json:"published_at"`
	Content     string      `json:"content"`
	Author      string      `json:"author"`
	ReadingTime int         `json:"reading_time"`
	Enclosures  []enclosure `json:"enclosures"`
	Tags        []string    `json:"tags"`
}

type feed struct {
	Title       string  `json:"title"`
	FeedURL     string  `json:"feed_url"`
	SiteURL     string  `json:"site_url"`
	Description string  `json:"description"`
	Language    string  `json:"language"`
	IconURL     string  `json:"icon_url"`
	TTLMinutes  int64   `json:"ttl_minutes"`
	Entries     []entry `json:"entries"`
}

// schemaVersion is the version at which Miniflux stops to migrate.
//
//go:linkname schemaVersion miniflux.app/v2/internal/database.schemaVersion
var schemaVersion int

func main() {
	if len(os.Args) == 1 || len(os.Args) == 2 && strings.HasPrefix(os.Args[1], "-") {
		cli.Parse()
		return
	}
	go endWithParent()
	if len(os.Args) == 3 && os.Args[1] == "migrate-to" {
		if err := migrateTo(os.Args[2]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 2 && (os.Args[1] == "entries" || os.Args[1] == "contents") {
		if err := applyRules(os.Stdin, os.Stdout, os.Args[1] == "contents"); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "trees" {
		if err := search(os.Stdin, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: miniflux [<address of a feed> | <option of Miniflux> | migrate-to <version> | entries | contents | trees]")
		os.Exit(2)
	}
	result, err := read(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(result); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// endWithParent ends this program when the one that started it is gone, so that it does not calculate for nobody.
func endWithParent() {
	for parent := os.Getppid(); ; time.Sleep(200 * time.Millisecond) {
		if os.Getppid() != parent {
			os.Exit(3)
		}
	}
}

func migrateTo(version string) error {
	number, err := strconv.Atoi(version)
	if err != nil || number < 0 || number > schemaVersion {
		return fmt.Errorf("no such version: %s", version)
	}
	schemaVersion = number
	options, err := config.NewConfigParser().ParseEnvironmentVariables()
	if err != nil {
		return err
	}
	db, err := database.NewConnectionPool(options.DatabaseURL(), 1, 1, options.DatabaseConnectionLifetime())
	if err != nil {
		return err
	}
	defer db.Close()
	return database.Migrate(db)
}

// read takes the same steps as Miniflux does when a user adds a feed.
func read(address string) (*feed, error) {
	options, err := config.NewConfigParser().ParseEnvironmentVariables()
	if err != nil {
		return nil, err
	}
	config.Opts = options

	request := fetcher.NewRequestBuilder().
		WithUserAgent("", options.HTTPClientUserAgent()).
		WithTimeout(options.HTTPClientTimeout())
	response := fetcher.NewResponseHandler(request.ExecuteRequest(address))
	defer response.Close()
	if failure := response.LocalizedError(); failure != nil {
		return nil, failure.Error()
	}
	body, failure := response.ReadBody(options.HTTPClientMaxBodySize())
	if failure != nil {
		return nil, failure.Error()
	}
	source, err := parser.ParseFeed(response.EffectiveURL(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}

	result := &feed{
		Title:       source.Title,
		FeedURL:     source.FeedURL,
		SiteURL:     source.SiteURL,
		Description: source.Description,
		Language:    source.Language,
		IconURL:     source.IconURL,
		TTLMinutes:  int64(source.TTL / time.Minute),
		Entries:     []entry{},
	}
	process(source, newUser)
	for _, item := range source.Entries {
		enclosures := []enclosure{}
		for _, file := range item.Enclosures {
			enclosures = append(enclosures, enclosure{file.URL, file.MimeType, file.Size})
		}
		result.Entries = append(result.Entries, entry{
			Hash:        item.Hash,
			Title:       item.Title,
			URL:         item.URL,
			CommentsURL: item.CommentsURL,
			Language:    item.Language,
			PublishedAt: item.Date.UTC().Format(time.RFC3339Nano), // unlike a time.Time, for every year
			Content:     item.Content,
			Author:      item.Author,
			ReadingTime: item.ReadingTime,
			Enclosures:  enclosures,
			Tags:        append([]string{}, item.Tags...),
		})
	}
	return result, nil
}

// newUser has the settings that matter for entries, as the database gives them to a new user.
var newUser = map[string]driver.Value{
	"show_reading_time":              true,
	"default_reading_speed":          int64(265),
	"cjk_reading_speed":              int64(500),
	"open_external_links_in_new_tab": true,
}

// process does with the entries of a feed what Miniflux does before it stores them, without a database.
func process(feed *model.Feed, user map[string]driver.Value) {
	db := sql.OpenDB(storedUser(user))
	defer db.Close()
	processor.ProcessFeedEntries(storage.NewStorage(db), feed, 1, false)
}

// storedUser is a database that only has a user. Columns without a value are empty.
type storedUser map[string]driver.Value

func (u storedUser) Connect(context.Context) (driver.Conn, error) { return u, nil }
func (u storedUser) Driver() driver.Driver                        { return nil }
func (u storedUser) Begin() (driver.Tx, error)                    { return nil, errors.ErrUnsupported }
func (u storedUser) Close() error                                 { return nil }

func (u storedUser) Prepare(query string) (driver.Stmt, error) {
	selected, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimSpace(query), "SELECT"), "FROM")
	row := &row{}
	for name := range strings.SplitSeq(selected, ",") {
		row.columns = append(row.columns, strings.TrimSpace(name))
	}
	for _, name := range row.columns {
		row.values = append(row.values, u[name])
	}
	if !strings.Contains(query, "always_open_external_links") {
		// The question whether an entry is stored already, and for its reading time.
		row.values = []driver.Value{int64(0)}
		row.columns = row.columns[:1]
	}
	return row, nil
}

// row is the answer to every query.
type row struct {
	columns []string
	values  []driver.Value
	isRead  bool
}

func (r *row) Close() error                               { return nil }
func (r *row) NumInput() int                              { return -1 }
func (r *row) Exec([]driver.Value) (driver.Result, error) { return nil, errors.ErrUnsupported }
func (r *row) Query([]driver.Value) (driver.Rows, error)  { return r, nil }
func (r *row) Columns() []string                          { return r.columns }

func (r *row) Next(values []driver.Value) error {
	if r.isRead {
		return io.EOF
	}
	r.isRead = true
	for i, value := range r.values {
		if value == nil {
			value = ""
			switch r.columns[i] {
			case "id", "entries_per_page":
				value = int64(1)
			case "is_admin", "keyboard_shortcuts", "entry_swipe", "mark_read_on_view", "mark_read_on_media_player_completion", "always_open_external_links":
				value = false
			case "media_playback_rate":
				value = 1.0
			case "last_login_at":
				value = time.Unix(0, 0)
			}
		}
		values[i] = value
	}
	return nil
}

// entryCase has entries of a feed, and the settings of its user.
type entryCase struct {
	UserBlock       string      `json:"user_block_filter_entry_rules"`
	UserKeep        string      `json:"user_keep_filter_entry_rules"`
	FeedBlock       string      `json:"block_filter_entry_rules"`
	FeedKeep        string      `json:"keep_filter_entry_rules"`
	Blocklist       string      `json:"blocklist_rules"`
	Keeplist        string      `json:"keeplist_rules"`
	URLRewrite      string      `json:"url_rewrite_rules"`
	Rewrite         string      `json:"rewrite_rules"`
	ShowReadingTime bool        `json:"show_reading_time"`
	ReadingSpeed    int64       `json:"default_reading_speed"`
	CJKReadingSpeed int64       `json:"cjk_reading_speed"`
	NewTab          bool        `json:"open_external_links_in_new_tab"`
	FeedURL         string      `json:"feed_url"`
	SiteURL         string      `json:"site_url"`
	Entries         []caseEntry `json:"entries"`
}

// caseEntry is an entry with its date in seconds and nanoseconds since the start of 1970.
type caseEntry struct {
	Title       string   `json:"title"`
	URL         string   `json:"url"`
	CommentsURL string   `json:"comments_url"`
	Content     string   `json:"content"`
	Author      string   `json:"author"`
	Tags        []string `json:"tags"`
	Enclosures  []string `json:"enclosures"`
	Seconds     int64    `json:"seconds"`
	Nanos       int64    `json:"nanos"`
	ReadingTime int      `json:"reading_time"`
}

type entryResult struct {
	IsValidURLRewrite bool        `json:"is_valid_url_rewrite"`
	Entries           []caseEntry `json:"entries"`
}

// applyRules reads a case in each line, and writes its result as one.
func applyRules(input io.Reader, output io.Writer, onlyContents bool) error {
	options, err := config.NewConfigParser().ParseEnvironmentVariables()
	if err != nil {
		return err
	}
	config.Opts = options
	decoder, encoder := json.NewDecoder(input), json.NewEncoder(output)
	for {
		var source entryCase
		if err := decoder.Decode(&source); errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return err
		}
		feed := &model.Feed{
			FeedURL:               source.FeedURL,
			SiteURL:               source.SiteURL,
			BlockFilterEntryRules: source.FeedBlock,
			KeepFilterEntryRules:  source.FeedKeep,
			BlocklistRules:        source.Blocklist,
			KeeplistRules:         source.Keeplist,
			UrlRewriteRules:       source.URLRewrite,
			RewriteRules:          source.Rewrite,
		}
		for _, item := range source.Entries {
			var enclosures model.EnclosureList
			for _, address := range item.Enclosures {
				enclosures = append(enclosures, &model.Enclosure{URL: address})
			}
			feed.Entries = append(feed.Entries, &model.Entry{
				Title: item.Title, URL: item.URL, CommentsURL: item.CommentsURL, Content: item.Content, Author: item.Author,
				Tags: item.Tags, Date: time.Unix(item.Seconds, item.Nanos).UTC(), ReadingTime: item.ReadingTime, Enclosures: enclosures,
			})
		}
		if onlyContents {
			for _, item := range feed.Entries {
				rewrite.ApplyContentRewriteRules(item, feed.RewriteRules)
			}
		} else {
			process(feed, map[string]driver.Value{
				"block_filter_entry_rules":       source.UserBlock,
				"keep_filter_entry_rules":        source.UserKeep,
				"show_reading_time":              source.ShowReadingTime,
				"default_reading_speed":          source.ReadingSpeed,
				"cjk_reading_speed":              source.CJKReadingSpeed,
				"open_external_links_in_new_tab": source.NewTab,
			})
		}
		result := entryResult{IsValidURLRewrite: rewrite.IsValidURLRewriteRules(source.URLRewrite), Entries: []caseEntry{}}
		for _, item := range feed.Entries {
			enclosures := []string{}
			for _, file := range item.Enclosures {
				enclosures = append(enclosures, file.URL)
			}
			result.Entries = append(result.Entries, caseEntry{
				Title: item.Title, URL: item.URL, CommentsURL: item.CommentsURL, Content: item.Content, Author: item.Author,
				Tags: append([]string{}, item.Tags...), Seconds: item.Date.Unix(), Nanos: int64(item.Date.Nanosecond()), ReadingTime: item.ReadingTime, Enclosures: enclosures,
			})
		}
		if err := encoder.Encode(result); err != nil {
			return err
		}
	}
}

// treeCase has selectors for a document. If there is an Inside, the first element that it finds gets what Fragment has in it.
type treeCase struct {
	HTML      string   `json:"html"`
	Scripts   bool     `json:"runs_scripts"`
	Inside    string   `json:"inside"`
	Fragment  string   `json:"fragment"`
	Selectors []string `json:"selectors"`
}

// treeResult has the document as HTML without its doctype, and for each selector the numbers of what it finds in the order of
// the document. A selector that cannot be read finds -1.
type treeResult struct {
	HTML  string  `json:"html"`
	Found [][]int `json:"found"`
}

func search(input io.Reader, output io.Writer) error {
	decoder, encoder := json.NewDecoder(input), json.NewEncoder(output)
	for {
		var source treeCase
		if err := decoder.Decode(&source); errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return err
		}
		if err := encoder.Encode(searchIn(source)); err != nil {
			return err
		}
	}
}

func searchIn(source treeCase) treeResult {
	document, err := html.ParseWithOptions(strings.NewReader(source.HTML), html.ParseOptionEnableScripting(source.Scripts))
	if err != nil {
		return treeResult{HTML: "unreadable", Found: [][]int{}}
	}
	if source.Inside != "" {
		if context := cascadia.Query(document, cascadia.MustCompile(source.Inside)); context != nil {
			nodes, err := html.ParseFragment(strings.NewReader(source.Fragment), context)
			if err != nil {
				return treeResult{HTML: "unreadable", Found: [][]int{}}
			}
			for _, node := range nodes {
				context.AppendChild(node)
			}
		}
	}
	result := treeResult{Found: [][]int{}}
	numbers := map[*html.Node]int{}
	for node := range document.Descendants() {
		numbers[node] = len(numbers)
	}
	for _, text := range source.Selectors {
		found := []int{}
		if selector, err := cascadia.ParseGroup(text); err != nil {
			found = append(found, -1)
		} else {
			for _, node := range cascadia.QueryAll(document, selector) {
				found = append(found, numbers[node])
			}
		}
		result.Found = append(result.Found, found)
	}
	var out strings.Builder
	for node := range document.ChildNodes() {
		if node.Type == html.DoctypeNode {
			continue
		}
		if err := html.Render(&out, node); err != nil {
			out.Reset()
			break
		}
	}
	result.HTML = out.String()
	return result
}

// Command miniflux reads a feed with Miniflux's own code and writes it as JSON,
// with the names and the order that miniflux_blood uses. Miniflux keeps this code
// in internal packages, so the command is built inside a checkout of Miniflux.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"time"

	"miniflux.app/v2/internal/config"
	"miniflux.app/v2/internal/reader/fetcher"
	"miniflux.app/v2/internal/reader/parser"
	"miniflux.app/v2/internal/reader/sanitizer"
	"miniflux.app/v2/internal/reader/urlcleaner"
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

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: miniflux <address of a feed>")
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
	// What follows is the part of processor.ProcessFeedEntries that cleans entries, with the settings of a new user and a
	// new feed. Its filters, rewrite rules, scraper and reading time are left out.
	feedURL, _ := url.Parse(source.FeedURL)
	siteURL, _ := url.Parse(source.SiteURL)
	for _, item := range source.Entries {
		entryURL, _ := url.Parse(item.URL)
		if cleaned, err := urlcleaner.RemoveTrackingParameters(feedURL, siteURL, entryURL); err == nil {
			item.URL = cleaned
		}
		item.Content = sanitizer.SanitizeHTML(item.URL, item.Content, &sanitizer.SanitizerOptions{OpenLinksInNewTab: true})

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

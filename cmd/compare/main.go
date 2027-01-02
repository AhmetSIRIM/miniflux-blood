// Command compare gives the same feeds to miniflux_blood and to Miniflux and
// reports every difference.
//
// It serves the sample feeds, the files named as arguments, damaged copies of all of
// them, and answers that are not plain files, such as redirects. Both programs fetch
// each address on their own. The command fails when two results differ.
//
// With -database it compares the servers instead, each on a database of its own, which
// it creates on that PostgreSQL server and removes again. Their names start with
// w_srv_compare_. A difference that is known has its reason next to the request in
// requests.go, and the command also fails if it is gone.
//
// With -rules it compares what the rules of users do to entries that are made up, and
// what CSS selectors find in documents that are made up. Our program is then the one
// of src/comparison.
//
// A program that takes too long or uses more than programs.MaxMemory is stopped, which
// fails the command, and no program runs on when the command ends, also if it is killed.
package main

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html"
	"log"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/AhmetSIRIM/miniflux-blood/cmd/internal/programs"
)

const samples = "testdata/feeds"

// patience is longer than both programs wait for a server.
const patience = time.Minute

// now stands for a date that a program took from the clock because the feed has none.
const now = "now"

type result struct {
	feed    map[string]any
	refusal string
}

func main() {
	log.SetFlags(0)
	if err := programs.Watch("compare"); err != nil {
		log.Fatal("compare: ", err)
	}
	ours := flag.String("ours", "", "the miniflux_blood program")
	theirs := flag.String("theirs", "", "the program built from testdata/miniflux")
	damaged := flag.Int("damaged", 0, "how many damaged copies to make of each feed")
	seed := flag.Uint64("seed", 1, "decides how the copies are damaged")
	database := flag.String("database", "", "the address of a PostgreSQL server: compare the programs as servers there, and not the feeds")
	port := flag.Int("port", 18081, "the first of the ports in a row for the servers")
	part := flag.String("part", allParts, "with -database, compare only this part: "+strings.Join(parts, ", "))
	rules := flag.Bool("rules", false, "compare the rules for entries, and not the feeds")
	update := flag.Bool("update", false, "store what Miniflux reads from the samples as the expected results")
	flag.Parse()
	if *ours == "" || *theirs == "" {
		log.Fatal("compare: -ours and -theirs are needed")
	}
	if *database != "" {
		if err := compareServers(*ours, *theirs, *database, *port, *part); err != nil {
			log.Fatal("compare: ", err)
		}
		return
	}
	if *rules {
		if err := compareRules(*ours, *theirs, *seed); err != nil {
			log.Fatal("compare: ", err)
		}
		return
	}
	if err := run(*ours, *theirs, *damaged, *seed, *update, flag.Args()); err != nil {
		log.Fatal("compare: ", err)
	}
}

// privateRequests counts the requests that no program should make.
var privateRequests atomic.Int64

// brotliFeed is a short feed that github.com/andybalholm/brotli packed, the package that Miniflux unpacks with.
var brotliFeed = func() []byte {
	packed, err := base64.StdEncoding.DecodeString("G3gAAETnliqhffbvm4ZiSQSmEkCd3HY6OPTkYM2DtsTjPMaWZUPGsVjdYkpSPa0cx9aDYNzIIxSaYDO+v9yz0905nAEI06iqbgE=")
	if err != nil {
		panic(err)
	}
	return packed
}()

func run(ours, theirs string, damaged int, seed uint64, update bool, extra []string) error {
	sampleFiles, err := filesOfSamples()
	if err != nil {
		return err
	}
	feeds := map[string][]byte{}
	for _, file := range append(slices.Clone(sampleFiles), extra...) {
		content, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		name := filepath.Base(file)
		if _, taken := feeds[name]; taken {
			return fmt.Errorf("two feeds are named %s", name)
		}
		feeds[name] = content
	}
	addDamaged(feeds, damaged, seed)

	listener, err := net.Listen("tcp", address)
	if err != nil {
		return err
	}
	server := &http.Server{Handler: routes(address, feeds)}
	go func() {
		if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
			log.Fatal("compare: ", err)
		}
	}()
	defer server.Close()

	paths := slices.Clone(answers)
	for name := range feeds {
		paths = append(paths, "/feeds/"+name)
	}
	slices.Sort(paths)
	if err := checkPrivateNetworks(ours, theirs); err != nil {
		return err
	}
	differences, refused, err := compareAll(ours, theirs, "http://"+address, paths)
	if err != nil {
		return err
	}
	fmt.Printf("%d addresses, %d refused by Miniflux, %d differ\n", len(paths), refused, differences)
	if differences > 0 {
		return errors.New("the programs do not agree")
	}
	for _, file := range sampleFiles {
		sample, err := read(theirs, "http://"+address+"/feeds/"+filepath.Base(file), true)
		if err != nil {
			return err
		}
		if sample.feed == nil {
			return fmt.Errorf("Miniflux does not read the sample %s: %s", file, sample.refusal)
		}
	}
	if update {
		return store(theirs, "http://"+address, sampleFiles)
	}
	return nil
}

func filesOfSamples() ([]string, error) {
	files, err := filepath.Glob(filepath.Join(samples, "*"))
	if err != nil {
		return nil, err
	}
	// The stored results are next to the samples.
	files = slices.DeleteFunc(files, func(file string) bool { return filepath.Ext(file) == ".json" })
	if len(files) == 0 {
		return nil, errors.New("no samples in " + samples)
	}
	return files, nil
}

func compareAll(ours, theirs, base string, paths []string) (differences, refused int, err error) {
	var group sync.WaitGroup
	var lock sync.Mutex
	queue := make(chan string)
	for range max(1, runtime.NumCPU()/2) {
		group.Go(func() {
			for path := range queue {
				expected, expectedErr := read(theirs, base+path, true)
				actual, actualErr := read(ours, base+path, true)
				lock.Lock()
				if failure := errors.Join(expectedErr, actualErr); failure != nil {
					err = errors.Join(err, failure)
				} else {
					if expected.feed == nil {
						refused++
					}
					if lines := compare(expected, actual); len(lines) > 0 {
						differences++
						fmt.Printf("%s\n  %s\n", path, strings.Join(lines, "\n  "))
					}
				}
				lock.Unlock()
			}
		})
	}
	for _, path := range paths {
		queue <- path
	}
	close(queue)
	group.Wait()
	return differences, refused, err
}

// checkPrivateNetworks makes sure that both programs leave this computer alone if they are not told otherwise.
func checkPrivateNetworks(programs ...string) error {
	for _, program := range programs {
		got, err := read(program, "http://"+address+"/private", false)
		if err != nil {
			return err
		}
		if got.feed != nil || privateRequests.Load() > 0 {
			return fmt.Errorf("%s connects to private networks without permission", program)
		}
	}
	return nil
}

// read runs a program for one address. Exit code 1 means that it refused the feed;
// anything else that is not a success is a broken program.
func read(program, address string, allowPrivate bool) (result, error) {
	var output, messages bytes.Buffer
	command := exec.Command(program, address)
	command.Env = append(os.Environ(), fmt.Sprintf("FETCHER_ALLOW_PRIVATE_NETWORKS=%t", allowPrivate))
	command.Stdout, command.Stderr = &output, &messages
	start := time.Now()
	place := fmt.Sprintf("%s %s", program, address)
	err := programs.Run(command, patience, func() string { return place })
	end := time.Now()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() == 1 {
		message := strings.TrimSpace(messages.String())
		if message == "" {
			return result{}, fmt.Errorf("%s refused %s without a reason", program, address)
		}
		return result{refusal: message}, nil
	}
	if err != nil {
		return result{}, fmt.Errorf("%s %s: %w: %s", program, address, err, messages.String())
	}
	decoder := json.NewDecoder(&output)
	decoder.UseNumber()
	var feed map[string]any
	if err := decoder.Decode(&feed); err != nil {
		return result{}, fmt.Errorf("%s %s: %w", program, address, err)
	}
	markNow(feed, start, end)
	return result{feed: feed}, nil
}

// markNow replaces the dates that fall within the run of the program.
func markNow(feed map[string]any, start, end time.Time) {
	entries, _ := feed["entries"].([]any)
	for _, item := range entries {
		entry, _ := item.(map[string]any)
		text, _ := entry["published_at"].(string)
		date, err := time.Parse(time.RFC3339Nano, text)
		if err == nil && !date.Before(start.Truncate(time.Second)) && !date.After(end) {
			entry["published_at"] = now
		}
	}
}

func compare(expected, actual result) []string {
	if expected.feed == nil || actual.feed == nil {
		if expected.feed == nil && actual.feed == nil {
			return nil
		}
		return []string{"Miniflux: " + outcome(expected), "ours:     " + outcome(actual)}
	}
	return differencesIn("", expected.feed, actual.feed)
}

func outcome(r result) string {
	if r.feed == nil {
		return "refused, " + r.refusal
	}
	return "read"
}

func differencesIn(path string, expected, actual any) []string {
	switch expected := expected.(type) {
	case map[string]any:
		other, ok := actual.(map[string]any)
		if !ok {
			break
		}
		var lines []string
		for key := range expected {
			if _, found := other[key]; !found {
				lines = append(lines, path+"."+key+" is missing")
				continue
			}
			lines = append(lines, differencesIn(path+"."+key, expected[key], other[key])...)
		}
		for key := range other {
			if _, found := expected[key]; !found {
				lines = append(lines, path+"."+key+" is not in Miniflux")
			}
		}
		slices.Sort(lines)
		return lines
	case []any:
		other, ok := actual.([]any)
		if !ok || len(other) != len(expected) {
			break
		}
		var lines []string
		for i := range expected {
			lines = append(lines, differencesIn(fmt.Sprintf("%s[%d]", path, i), expected[i], other[i])...)
		}
		return lines
	}
	if reflect.DeepEqual(expected, actual) {
		return nil
	}
	return []string{fmt.Sprintf("%s: Miniflux %.200q, ours %.200q", path, fmt.Sprint(expected), fmt.Sprint(actual))}
}

// addDamaged adds copies of every feed with a few bytes removed, repeated or replaced.
func addDamaged(feeds map[string][]byte, copies int, seed uint64) {
	names := make([]string, 0, len(feeds))
	for name := range feeds {
		names = append(names, name)
	}
	slices.Sort(names)
	pieces := []string{"<", ">", "&", "\"", "</", "]]>", "<![CDATA[", "<!--", "&#0;", "\x80", "\x00", "<title>", "</item>", "/>", "{", "}", "[", ",", ":", "null", "\\ud83d"}
	random := rand.New(rand.NewPCG(seed, 0))
	for _, name := range names {
		if len(feeds[name]) == 0 {
			continue
		}
		for i := range copies {
			content := slices.Clone(feeds[name])
			for range 1 + random.IntN(3) {
				start := random.IntN(len(content))
				end := min(len(content), start+1+random.IntN(12))
				switch random.IntN(3) {
				case 0:
					content = slices.Delete(content, start, end)
				case 1:
					content = slices.Insert(content, start, slices.Clone(content[start:end])...)
				case 2:
					content = slices.Replace(content, start, end, []byte(pieces[random.IntN(len(pieces))])...)
				}
				if len(content) == 0 {
					break
				}
			}
			feeds[fmt.Sprintf("%s-damaged-%d", name, i)] = content
		}
	}
}

// store writes what Miniflux reads from each sample next to it.
func store(theirs, base string, files []string) error {
	for _, file := range files {
		read, err := read(theirs, base+"/feeds/"+filepath.Base(file), true)
		if err != nil {
			return err
		}
		if read.feed == nil {
			return fmt.Errorf("Miniflux refused the sample %s: %s", file, read.refusal)
		}
		var text bytes.Buffer
		encoder := json.NewEncoder(&text)
		encoder.SetEscapeHTML(false)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(read.feed); err != nil {
			return err
		}
		if err := os.WriteFile(strings.TrimSuffix(file, filepath.Ext(file))+".json", text.Bytes(), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// address is where the feeds are served. The stored results contain it.
const address = "127.0.0.1:18080"

const shortFeed = `<rss><channel><title>A &amp;amp; B</title><link>/home</link><item><title>One</title><link>1</link></item></channel></rss>`

// answers are the addresses that routes serves besides the feeds.
var answers = []string{
	"/redirect", "/redirect#part", "/redirect-cut-off", "/redirect-too-large", "/redirect-not-gzip", "/redirect-twice", "/redirect-signed-in", "/redirect-cut-off#part", "/redirect-cut-off?a=b#p%20q",
	"/brotli", "/brotli-broken", "/brotli-tail",
	"/redirect-to/0", "/redirect-to/1", "/redirect-to/2", "/redirect-to/3", "/redirect-to/4", "/redirect-to/5", "/redirect-to/6",
	"/request", "/request?a=b&c=%20d", "/request/a%2fb;c", "/gzip-name", "/gzip-list", "/gzip-tail", "/plain-as-gzip", "/short-feed?a=100%&b=%zz", "/redirects/9", "/redirects/10", "/redirect-loop", "/redirect-nowhere", "/redirect-empty",
	"/short-feed#part", "/gzip", "/gzip-broken", "/gzip-bomb", "/empty", "/cut-off", "/too-large", "/largest",
	"/status/204", "/status/304", "/status/400", "/status/401", "/status/403", "/status/404", "/status/410",
	"/status/429", "/status/500", "/status/503", "/hang-up", "/missing-page", "/spaced/a b", "/spaced/é?q=ü", "/spaced/a%2fb", "/spaced/%7Ea", "/%zz",
}

// routes serves the feeds and the answers at this host.
func routes(host string, feeds map[string][]byte) *http.ServeMux {
	const limit = 15 * 1024 * 1024
	mux := http.NewServeMux()
	page := func(path string, handler http.HandlerFunc) { mux.HandleFunc(path, handler) }
	send := func(content []byte) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) { w.Write(content) }
	}
	encoded := func(encoding string, content []byte) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Encoding", encoding)
			w.Write(content)
		}
	}
	padded := func(size int) []byte {
		return append([]byte(shortFeed), bytes.Repeat([]byte(" "), size-len(shortFeed))...)
	}

	page("/feeds/{name}", func(w http.ResponseWriter, r *http.Request) {
		content, found := feeds[r.PathValue("name")]
		if !found {
			http.NotFound(w, r)
			return
		}
		w.Write(content)
	})
	page("/short-feed", send([]byte(shortFeed)))
	page("/redirect", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/moved/feed?a=b", http.StatusMovedPermanently)
	})
	page("/moved/feed", send([]byte(shortFeed)))
	page("/redirects/{left}", func(w http.ResponseWriter, r *http.Request) {
		var left int
		if _, err := fmt.Sscan(r.PathValue("left"), &left); err != nil || left == 0 {
			w.Write([]byte(shortFeed))
			return
		}
		http.Redirect(w, r, fmt.Sprintf("/redirects/%d", left-1), http.StatusFound)
	})
	page("/redirect-loop", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/redirect-loop", http.StatusFound)
	})
	page("/redirect-nowhere", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusFound)
		w.Write([]byte(shortFeed))
	})
	page("/redirect-empty", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", "")
		w.WriteHeader(http.StatusFound)
		w.Write([]byte(shortFeed))
	})
	// The target is not a word that http.Redirect would clean up.
	goTo := func(w http.ResponseWriter, targets ...string) {
		for _, target := range targets {
			w.Header().Add("Location", target)
		}
		w.WriteHeader(http.StatusFound)
	}
	targets := []string{"/spaced/a b", "/spaced/a[1]", "/spaced/\xe9", "/short-feed#new", "short-feed", "//" + host + "/short-feed", "\\short-feed"}
	page("/redirect-to/{number}", func(w http.ResponseWriter, r *http.Request) {
		var number int
		if _, err := fmt.Sscan(r.PathValue("number"), &number); err != nil || number < 0 || number >= len(targets) {
			http.NotFound(w, r)
			return
		}
		goTo(w, targets[number])
	})
	page("/redirect-twice", func(w http.ResponseWriter, _ *http.Request) { goTo(w, "/short-feed", "/missing-page") })
	page("/redirect-signed-in", func(w http.ResponseWriter, _ *http.Request) { goTo(w, "http://ada:a%20b@"+host+"/request") })
	page("/redirect-cut-off", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "100")
		goTo(w, "/request")
	})
	page("/redirect-too-large", func(w http.ResponseWriter, _ *http.Request) {
		goTo(w, "/request")
		w.Write(padded(limit + 1))
	})
	page("/redirect-not-gzip", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		goTo(w, "/short-feed")
		w.Write([]byte("text"))
	})
	// Gives the request back as the title, so that the requests of both programs are compared as well.
	request := func(w http.ResponseWriter, r *http.Request) {
		title := r.Method + " " + r.RequestURI
		for _, name := range []string{"Accept", "Accept-Encoding", "Authorization", "Connection", "Cookie", "Referer"} {
			title += fmt.Sprintf(" %s=%q", name, r.Header.Values(name))
		}
		fmt.Fprintf(w, "<rss><channel><title>%s</title></channel></rss>", html.EscapeString(title))
	}
	page("/request", request)
	page("/request/{rest...}", request)
	page("/private", func(w http.ResponseWriter, _ *http.Request) {
		privateRequests.Add(1)
		w.Write([]byte(shortFeed))
	})
	page("/brotli", encoded("br", brotliFeed))
	page("/brotli-broken", encoded("br", brotliFeed[:40]))
	page("/brotli-tail", encoded("BR", append(slices.Clone(brotliFeed), "tail"...)))
	page("/gzip-name", encoded("x-gzip", compressed([]byte(shortFeed))))
	page("/gzip-list", encoded("gzip, identity", compressed([]byte(shortFeed))))
	page("/gzip-tail", encoded("GZIP", append(compressed([]byte(shortFeed)), "tail"...)))
	page("/plain-as-gzip", encoded("x-gzip", []byte(shortFeed)))
	page("/gzip", encoded("gzip", compressed([]byte(shortFeed))))
	page("/gzip-broken", encoded("gzip", compressed([]byte(shortFeed))[:40]))
	page("/gzip-bomb", encoded("gzip", compressed(padded(limit+1))))
	page("/empty", send(nil))
	page("/cut-off", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", fmt.Sprint(len(shortFeed)+10))
		w.Write([]byte(shortFeed))
	})
	page("/too-large", send(padded(limit+1)))
	page("/largest", send(padded(limit)))
	page("/status/{code}", func(w http.ResponseWriter, r *http.Request) {
		var code int
		if _, err := fmt.Sscan(r.PathValue("code"), &code); err != nil {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(code)
		if code >= 400 {
			w.Write([]byte(shortFeed))
		}
	})
	page("/hang-up", func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) })
	page("/spaced/{name}", send([]byte(shortFeed)))
	return mux
}

func compressed(content []byte) []byte {
	var buffer bytes.Buffer
	writer := gzip.NewWriter(&buffer)
	writer.Write(content)
	writer.Close()
	return buffer.Bytes()
}

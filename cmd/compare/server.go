package main

import (
	"bufio"
	"bytes"
	"compress/flate"
	"compress/gzip"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/AhmetSIRIM/miniflux-blood/cmd/internal/programs"
	"github.com/andybalholm/brotli"
	_ "github.com/lib/pq"
)

// exchange is a request in the bytes that go over the wire.
type exchange struct {
	name    string
	request string
	// later is the rest of the request. It follows after the status 100, or after a pause without an answer.
	later string
	// ends says that the client sends nothing more, and only waits.
	ends bool
	// differs says why the programs do not agree. They must not agree then, so that docs/differences.md stays right.
	differs string
	// allows is one of the limits for what may differ. The programs can also agree then.
	allows string
	// before runs before the request, and query in both databases after that.
	before func()
	query  string
	// hasTies says that the answer is a list with feeds that can be in any order among each other.
	hasTies bool
}

// setting is an environment for both servers, and what they are asked in it.
type setting struct {
	name      string
	variables []string
	// prepared are queries that run before the requests. With them, each request is also followed by a look at the tables.
	prepared  []string
	exchanges []exchange
}

// side is one of the two programs with its own database and port.
type side struct {
	name     string
	program  string
	address  string
	database string
	store    *sql.DB

	command *exec.Cmd
	running *programs.Program
	// exited gets the result of the program when it ends.
	exited chan error
	log    *os.File
	// asked is when the last request began.
	asked time.Time
	// read says how much of the log was looked at.
	read int64
	// created and started are the times of the database before it was filled, and before the requests of a setting.
	created, started string
	// token is the newest key that the program has made.
	token string
}

const (
	adminName     = "admin"
	adminPassword = "test123"
	apiKey        = "a key for both servers"
	// stylesheetPart makes an answer that is long enough to be packed, and has what encoding/json escapes.
	stylesheetPart = "a > b { content: \"<&>\\\u2028\u2029\b\f\x01\x7f é 👋\"; }\n\t"
)

// The parts of the comparison of the servers, which take about the same time.
const (
	allParts      = "all"
	requestsPart  = "requests"
	newFeedsPart  = "new-feeds"
	refreshesPart = "refreshes"
)

var parts = []string{requestsPart, newFeedsPart, refreshesPart}

// compareServers starts both programs as servers, each on a database of its own, and sends the same requests to them.
//
// Each part has all that it needs, so that the parts can run on different computers.
func compareServers(ours, theirs, database string, port int, part string) error {
	if part != allParts && !slices.Contains(parts, part) {
		return fmt.Errorf("-part is none of %s", strings.Join(parts, ", "))
	}
	isIn := func(name string) bool {
		// No job would run it.
		if !slices.Contains(parts, name) {
			panic("the list of parts does not have " + name)
		}
		return part == allParts || part == name
	}
	sides := []*side{
		{name: "miniflux", program: theirs, address: fmt.Sprintf("127.0.0.1:%d", port)},
		{name: "ours", program: ours, address: fmt.Sprintf("127.0.0.1:%d", port+1)},
	}
	admin, err := openStore(database)
	if err != nil {
		return err
	}
	defer admin.Close()
	for _, s := range sides {
		name := "w_srv_compare_" + s.name
		if err := s.createDatabase(admin, database, name); err != nil {
			return err
		}
		defer func() {
			s.store.Close()
			if _, err := admin.Exec("DROP DATABASE " + name + " WITH (FORCE)"); err != nil {
				fmt.Fprintln(os.Stderr, "compare:", err)
			}
		}()
		defer s.kill()
	}

	// Programs that this command starts get its limits only after it has set them.
	var files syscall.Rlimit
	if err := errors.Join(syscall.Getrlimit(syscall.RLIMIT_NOFILE, &files), syscall.Setrlimit(syscall.RLIMIT_NOFILE, &files)); err != nil {
		return err
	}

	if err := checkParts(); err != nil {
		return err
	}
	feeds, err := serveFeeds(port + 2)
	if err != nil {
		return err
	}
	defer feeds.close()

	total, known, differences := 0, 0, 0
	count := func(name, differs string, lines []string) {
		total++
		if others := unexplained(differs, lines); len(others) > 0 {
			differs, lines = "", others
		}
		switch {
		case differs != "" && len(lines) == 0:
			differences++
			fmt.Printf("%s\n  both programs agree, but should not: %s\n", name, differs)
		case differs != "":
			known++
		case len(lines) > 0:
			differences++
			fmt.Printf("%s\n  %s\n", name, strings.Join(lines, "\n  "))
		}
	}

	if isIn(requestsPart) {
		taken, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return err
		}
		defer taken.Close()
		for _, refusal := range append(refusals, refusedStart{variables: []string{"LISTEN_ADDR=" + taken.Addr().String()}}) {
			lines, err := compareRefusals(sides, refusal)
			if err != nil {
				return err
			}
			count("start with "+strings.Join(refusal.variables, " "), refusal.differs, lines)
		}
	}
	var all []setting
	for _, group := range []struct {
		part     string
		settings func() []setting
	}{{requestsPart, settings}, {newFeedsPart, feeds.settings}, {refreshesPart, feeds.refreshes}} {
		if isIn(group.part) {
			all = append(all, group.settings()...)
		}
	}
	for _, setting := range all {
		for _, s := range sides {
			if err := s.start(setting.variables); err != nil {
				return fmt.Errorf("%s: %w", setting.name, err)
			}
		}
		count(setting.name+", start of the log", "", differencesInLog(sides, false))
		for _, s := range sides {
			if err := s.timeOfDatabase(&s.started); err != nil {
				return err
			}
		}
		for _, query := range setting.prepared {
			for _, s := range sides {
				if _, err := s.store.Exec(query); err != nil {
					return err
				}
			}
		}
		for _, exchange := range setting.exchanges {
			if exchange.before != nil {
				exchange.before()
			}
			if exchange.query != "" {
				for _, s := range sides {
					if _, err := s.store.Exec(exchange.query); err != nil {
						return fmt.Errorf("%s, %s: %w", setting.name, exchange.name, err)
					}
				}
			}
			lines, err := compareAnswers(sides, exchange)
			if err != nil {
				return fmt.Errorf("%s, %s: %w", setting.name, exchange.name, err)
			}
			if len(setting.prepared) > 0 {
				rows, err := differencesInTables(sides)
				if err != nil {
					return fmt.Errorf("%s, %s: %w", setting.name, exchange.name, err)
				}
				lines = append(lines, rows...)
				if len(rows) > 0 && exchange.allows != "" {
					// The next comparison would find the same again.
					for _, s := range sides {
						if _, err := s.store.Exec("UPDATE feeds SET parsing_error_msg = 'known' WHERE parsing_error_msg <> ''"); err != nil {
							return err
						}
					}
				}
			}
			differs := exchange.differs
			if exchange.allows != "" && len(lines) > 0 {
				differs = exchange.allows
			}
			count(setting.name+", "+exchange.name, differs, lines)
		}
		if setting.name == "defaults" {
			if err := compareWithLockedDatabase(sides, count); err != nil {
				return err
			}
			if err := compareWithBrokenDatabase(admin, sides, count); err != nil {
				return err
			}
			for _, s := range sides {
				if err := s.checkTimes(); err != nil {
					return err
				}
			}
		}
		for _, s := range sides {
			if err := s.stop(); err != nil {
				return fmt.Errorf("%s: %w", setting.name, err)
			}
		}
		count(setting.name+", end of the log", "", differencesInLog(sides, false))
		if setting.name == "categories" {
			if err := comparePairs(sides, count); err != nil {
				return err
			}
		}
	}
	if isIn(requestsPart) {
		for _, compare := range []func([]*side, func(name, differs string, lines []string)) error{compareLateAnswers, compareHalfRequests} {
			if err := compare(sides, count); err != nil {
				return err
			}
		}
		if err := compareFewFiles(sides, files, count); err != nil {
			return err
		}
		for _, s := range sides {
			if err := checkMemory(s); err != nil {
				return err
			}
		}
		for _, check := range []func(*side) error{checkEarlyAnswers, checkClients, checkLogins, checkSlowReader, checkMissingReader} {
			if err := check(sides[1]); err != nil {
				return err
			}
		}
	}
	if isIn(newFeedsPart) {
		if err := checkNewFeeds(sides[1], feeds); err != nil {
			return err
		}
	}
	if isIn(refreshesPart) {
		if err := checkRefreshes(sides[1], feeds); err != nil {
			return err
		}
	}
	fmt.Printf("%d comparisons of the servers, %d known differences, %d differ\n", total, known, differences)
	if differences > 0 {
		return errors.New("the servers do not agree")
	}
	return nil
}

// openStore connects to a database for queries of this command. None of them waits for a lock without an end.
func openStore(database string) (*sql.DB, error) {
	address, err := url.Parse(database)
	if err != nil {
		return nil, err
	}
	query := address.Query()
	query.Set("statement_timeout", strconv.FormatInt(patience.Milliseconds(), 10))
	query.Set("connect_timeout", strconv.Itoa(int(patience.Seconds())))
	address.RawQuery = query.Encode()
	return sql.Open("postgres", address.String())
}

func (s *side) createDatabase(admin *sql.DB, database, name string) error {
	if _, err := admin.Exec("DROP DATABASE IF EXISTS " + name + " WITH (FORCE)"); err != nil {
		return err
	}
	if _, err := admin.Exec("CREATE DATABASE " + name); err != nil {
		return err
	}
	address, err := url.Parse(database)
	if err != nil {
		return err
	}
	address.Path = "/" + name
	s.database = address.String()
	if s.store, err = openStore(s.database); err != nil {
		return err
	}
	if err := s.timeOfDatabase(&s.created); err != nil {
		return err
	}
	// The first start fills the database, and the second one finds the user.
	for range 2 {
		if err := s.start([]string{"RUN_MIGRATIONS=1", "CREATE_ADMIN=1", "ADMIN_USERNAME=" + adminName, "ADMIN_PASSWORD=" + adminPassword}); err != nil {
			return err
		}
		if err := s.stop(); err != nil {
			return err
		}
	}
	if lines := s.lines(); !slices.Contains(lines, `level=INFO msg="Skipping admin user creation because it already exists" username=admin`) {
		return fmt.Errorf("%s does not say that it found the user: %q", s.name, lines)
	}
	for _, query := range []string{
		"INSERT INTO api_keys (user_id, token_hash, description) VALUES (1, sha256(convert_to('" + apiKey + "', 'UTF8')), 'compare')",
		// A user without a password, as one that another service logs in.
		"INSERT INTO users (username, password) VALUES ('nobody', '')",
		// A hash of bytes that are no UTF-8.
		`INSERT INTO users (username, password) VALUES ('binary', '$2a$04$SYoKe78/4.ce.KDmx09FSuXyCh4Xfq/o85yjJ6/U4T1MZth/CeehC')`,
		// A hash that takes long to compare with.
		`INSERT INTO users (username, password) VALUES ('slow', '$2a$13$SYoKe78/4.ce.KDmx09FSuXyCh4Xfq/o85yjJ6/U4T1MZth/CeehC')`,
		"UPDATE users SET media_playback_rate = 1.25, stylesheet = '" + strings.Repeat(stylesheetPart, 10) + "' WHERE id = 1",
	} {
		if _, err := s.store.Exec(query); err != nil {
			return err
		}
	}
	return nil
}

// timeOfDatabase asks the database, because it also decides the times in its rows.
func (s *side) timeOfDatabase(now *string) error {
	return s.store.QueryRow("SELECT now()::text").Scan(now)
}

// variables returns the environment of the program without the settings of whoever runs this command.
func (s *side) variables(extra []string) []string {
	known := []string{"HOME", "PATH", "TMPDIR", "USER"}
	out := []string{"DATABASE_URL=" + s.database, "LISTEN_ADDR=" + s.address}
	for _, name := range known {
		out = append(out, name+"="+os.Getenv(name))
	}
	return append(out, extra...)
}

func (s *side) start(extra []string) error {
	if s.log != nil {
		s.log.Close()
	}
	var err error
	// The program writes into a file by itself, so that no line waits in this command.
	if s.log, err = os.CreateTemp("", "compare-"+s.name); err != nil {
		return err
	}
	if err := os.Remove(s.log.Name()); err != nil {
		return err
	}
	s.read = 0
	return s.run(extra, s.log)
}

// run starts the program with this file for its log, and waits until it answers.
func (s *side) run(extra []string, log *os.File) error {
	s.command = exec.Command(s.program)
	s.command.Env = s.variables(extra)
	s.command.Stdout = log
	// Only what goes to the right place counts.
	if !slices.Contains(extra, "LOG_FILE=stdout") {
		s.command.Stderr = log
	}
	running, err := programs.Start(s.command, programs.NoLimit, func() string { return s.name })
	if err != nil {
		s.command = nil
		return err
	}
	s.running = running
	s.exited = make(chan error, 1)
	go func() { s.exited <- running.Wait() }()
	for start := time.Now(); time.Since(start) < patience; time.Sleep(20 * time.Millisecond) {
		answer, err := s.ask("GET", "GET /liveness HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n")
		if err == nil && answer.status == http.StatusOK {
			return nil
		}
		select {
		case err := <-s.exited:
			s.command = nil
			return fmt.Errorf("%s has ended: %v: %q", s.name, err, s.lines())
		default:
		}
	}
	s.kill()
	return fmt.Errorf("%s does not answer: %q", s.name, s.lines())
}

// stop asks the program to end, which has to be a success.
func (s *side) stop() error {
	if err := s.command.Process.Signal(syscall.SIGTERM); err != nil {
		return err
	}
	timer := time.AfterFunc(patience, s.running.Kill)
	err := <-s.exited
	timer.Stop()
	s.command = nil
	if err != nil {
		return fmt.Errorf("%s did not stop well: %w: %q", s.name, err, s.lines())
	}
	return nil
}

func (s *side) kill() {
	if s.command != nil {
		s.running.Kill()
		<-s.exited
		s.command = nil
	}
}

// lines returns the new lines of the log without the address, which is different on purpose.
func (s *side) lines() []string {
	content, err := io.ReadAll(io.NewSectionReader(s.log, s.read, math.MaxInt64-s.read))
	if err != nil {
		return []string{err.Error()}
	}
	s.read += int64(len(content))
	lines := strings.FieldsFunc(strings.ReplaceAll(string(content), s.address, "ADDRESS"), func(char rune) bool { return char == '\n' })
	for number, line := range lines {
		if match := nextCheck.FindStringSubmatch(line); match != nil {
			if at, err := time.Parse("2006-01-02T15:04:05.000Z07:00", match[2]); err == nil && len(match[2]) == len(at.Format("2006-01-02T15:04:05.000Z07:00")) {
				lines[number] = match[1] + fmt.Sprintf("in %.0f minutes", at.Sub(s.asked).Minutes()) + at.Format("Z07:00")
			}
		}
	}
	return lines
}

// checkTimes makes sure that the program stored when the user logged in and when the key was used.
func (s *side) checkTimes() error {
	var login, use bool
	if err := s.store.QueryRow("SELECT last_login_at > now() - interval '1 hour' FROM users WHERE id = 1").Scan(&login); err != nil || !login {
		return fmt.Errorf("%s does not store the time of a login: %w", s.name, err)
	}
	if err := s.store.QueryRow("SELECT last_used_at > now() - interval '1 hour' FROM api_keys").Scan(&use); err != nil || !use {
		return fmt.Errorf("%s does not store when a key was used: %w", s.name, err)
	}
	return nil
}

type answer struct {
	status int
	header http.Header
	body   string
}

// pause is long enough for a server to read what came before it.
const pause = 300 * time.Millisecond

func (s *side) ask(method, request string) (answer, error) {
	return s.askAndEnd(method, exchange{request: request})
}

// askAndEnd also sends the rest of the request, and closes its side of the connection if the request ends.
func (s *side) askAndEnd(method string, exchange exchange) (answer, error) {
	s.asked = time.Now()
	connection, err := net.DialTimeout("tcp", s.address, patience)
	if err != nil {
		return answer{}, err
	}
	defer connection.Close()
	connection.SetDeadline(time.Now().Add(patience))
	// A server can answer and close before it has read everything, so this can fail without harm.
	continues := make(chan bool, 1)
	go func() {
		io.WriteString(connection, strings.ReplaceAll(exchange.request, "{token}", s.token))
		if exchange.later != "" {
			select {
			case <-continues:
			case <-time.After(pause):
			}
			io.WriteString(connection, exchange.later)
		}
		if exchange.ends {
			connection.(*net.TCPConn).CloseWrite()
		}
	}()
	start := time.Now()
	var received bytes.Buffer
	reader := bufio.NewReader(io.TeeReader(connection, &received))
	response, err := http.ReadResponse(reader, &http.Request{Method: method})
	asksForBody := err == nil && response.StatusCode == http.StatusContinue
	if asksForBody {
		continues <- true
		response, err = http.ReadResponse(reader, &http.Request{Method: method})
	}
	if exchange.ends && errors.Is(err, io.ErrUnexpectedEOF) {
		// The connection is closed without an answer.
		return answer{header: http.Header{}}, nil
	}
	if err != nil {
		return answer{}, fmt.Errorf("%s: %w", s.name, err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return answer{}, fmt.Errorf("%s: %w", s.name, err)
	}
	got := answer{status: response.StatusCode, header: response.Header}
	// The package takes this header away, and does not say that HTTP/1.0 had none.
	if found := connectionHeader.FindSubmatch(received.Bytes()); found != nil {
		got.header.Set("Connection", string(found[1]))
	}
	got.header.Set("Protocol", response.Proto)
	if asksForBody {
		got.header.Set("Continue", "sent")
	}
	// Go sends longer bodies in chunks. Either way has to name the right length.
	if method != "HEAD" && (len(response.TransferEncoding) > 0 || response.ContentLength == int64(len(body))) && len(body) > 0 {
		got.header.Set("Content-Length", "right")
	}
	if method == "HEAD" {
		got.markTimes(start)
		return got, nil
	}
	if got.body, err = unpacked(response.Header.Get("Content-Encoding"), body); err != nil {
		return answer{}, fmt.Errorf("%s: %w", s.name, err)
	}
	got.markTimes(start)
	if found := newToken.FindStringSubmatch(got.body); found != nil {
		s.token = found[1]
		got.body = strings.Replace(got.body, found[1], "token", 1)
	}
	return got, nil
}

func unpacked(encoding string, body []byte) (string, error) {
	var reader io.Reader = bytes.NewReader(body)
	switch encoding {
	case "br":
		reader = brotli.NewReader(reader)
	case "gzip":
		packed, err := gzip.NewReader(reader)
		if err != nil {
			return "", err
		}
		reader = packed
	case "deflate":
		reader = flate.NewReader(reader)
	}
	content, err := io.ReadAll(reader)
	return string(content), err
}

var (
	times    = regexp.MustCompile(`"(last_login_at|last_used_at|created_at|checked_at|next_check_at)":"([^"]{19}[.0-9]*)([^"]*)"`)
	newToken = regexp.MustCompile(`"token":"([0-9a-f]{64})"`)
	// connectionHeader finds the line in the last head. The one before it, with the status 100, has no headers.
	connectionHeader = regexp.MustCompile(`^(?:HTTP/1.1 100 Continue\r\n\r\n)?(?:[^\r]+\r\n)+?Connection: ([^\r]*)\r\n`)
	// The program itself decides these, so they only have to be there.
	buildFacts = regexp.MustCompile(`"(commit|build_date|go_version|compiler)":"[^"]+"`)
)

// markTimes replaces the times that are right now, and the times of this run in the bodies.
func (a *answer) markTimes(start time.Time) {
	isNow := func(at time.Time, err error) bool {
		return err == nil && !at.Before(start.Add(-2*time.Second)) && !at.After(time.Now().Add(2*time.Second))
	}
	if isNow(http.ParseTime(a.header.Get("Date"))) {
		a.header.Set("Date", now)
	}
	a.body = buildFacts.ReplaceAllString(a.body, `"$1":"known"`)
	a.body = times.ReplaceAllStringFunc(a.body, func(pair string) string {
		found := times.FindStringSubmatch(pair)
		if at, err := time.Parse(time.RFC3339Nano, found[2]+found[3]); err == nil && time.Since(at).Abs() < time.Hour {
			return fmt.Sprintf("%q:%q", found[1], now+found[3])
		}
		return pair
	})
}

func compareAnswers(sides []*side, exchange exchange) ([]string, error) {
	method, _, _ := strings.Cut(exchange.request, " ")
	expected, err := sides[0].askAndEnd(method, exchange)
	if err != nil {
		return nil, err
	}
	actual, err := sides[1].askAndEnd(method, exchange)
	if err != nil {
		return nil, err
	}
	var lines []string
	note := func(what string, expected, actual any) {
		lines = append(lines, fmt.Sprintf("%s: Miniflux %.300q, ours %.300q", what, fmt.Sprint(expected), fmt.Sprint(actual)))
	}
	if expected.status != actual.status {
		note("status", expected.status, actual.status)
	}
	names := maps.Clone(expected.header)
	maps.Copy(names, actual.header)
	for _, name := range slices.Sorted(maps.Keys(names)) {
		if name == "Content-Length" && method == "HEAD" && isNear(expected.header.Get(name), actual.header.Get(name)) {
			continue
		}
		if !slices.Equal(expected.header[name], actual.header[name]) {
			note(name, expected.header[name], actual.header[name])
		}
	}
	if exchange.hasTies {
		isCategory := strings.Contains(exchange.request, " /v1/categories/")
		if expected.body, err = sides[0].withoutTies(expected.body, isCategory); err != nil {
			return nil, err
		}
		if actual.body, err = sides[1].withoutTies(actual.body, isCategory); err != nil {
			return nil, err
		}
	}
	if expected.body != actual.body {
		note("body", expected.body, actual.body)
	}
	_, isLimited := limits[exchange.differs]
	lines = append(lines, differencesInLog(sides, exchange.differs != "" && !isLimited)...)
	return lines, nil
}

// isNear allows for the times and the facts about the program, whose lengths are not the same.
func isNear(expected, actual string) bool {
	a, err := strconv.Atoi(expected)
	b, otherErr := strconv.Atoi(actual)
	return err == nil && otherErr == nil && max(a-b, b-a) < 50
}

// compareRefusals starts both programs with settings that they have to refuse.
func compareRefusals(sides []*side, refusal refusedStart) ([]string, error) {
	var results []string
	for _, s := range sides {
		var written bytes.Buffer
		command := exec.Command(s.program)
		command.Env = s.variables(refusal.variables)
		command.Stdout, command.Stderr = &written, &written
		err := programs.Run(command, patience, func() string { return s.name })
		output := written.String()
		exit, isExit := errors.AsType[*exec.ExitError](err)
		if !isExit || exit.ExitCode() != 1 {
			if refusal.differs != "" {
				results = append(results, "no refusal")
				continue
			}
			return nil, fmt.Errorf("%s with %v: not refused: %v %s", s.name, refusal.variables, err, output)
		}
		results = append(results, strings.ReplaceAll(strings.TrimSpace(output), s.address, "ADDRESS"))
	}
	if results[0] == results[1] {
		return nil, nil
	}
	// A known difference is in the last line, which says why the program stops, and not in the log before it.
	if before, other := beforeLastLine(results[0]), beforeLastLine(results[1]); !strings.Contains(before, other) {
		return nil, fmt.Errorf("start with %q: Miniflux logs %q, ours %q", refusal.variables, before, other)
	}
	return []string{"Miniflux: " + results[0], "ours:     " + results[1]}, nil
}

func beforeLastLine(text string) string { return text[:strings.LastIndexByte(text, '\n')+1] }

// compareWithLockedDatabase makes more requests wait for the database than there are connections to it, and looks at what
// both programs still answer. At the end it tells them to stop while requests wait.
func compareWithLockedDatabase(sides []*side, count func(name, differs string, lines []string)) error {
	const connections, requests = 20, 25
	me := get("/v1/me", "Authorization: "+basic(adminName, adminPassword))
	for _, stops := range []bool{false, true} {
		var unlocks []*sql.Tx
		defer func() {
			for _, unlock := range unlocks {
				unlock.Rollback()
			}
		}()
		statuses := make([]chan int, len(sides))
		for at, s := range sides {
			lock, err := s.store.Begin()
			if err != nil {
				return err
			}
			unlocks = append(unlocks, lock)
			if _, err := lock.Exec("LOCK TABLE users IN ACCESS EXCLUSIVE MODE"); err != nil {
				return err
			}
			statuses[at] = make(chan int, requests)
			for range requests {
				go func() {
					answer, _ := s.ask("GET", me)
					statuses[at] <- answer.status
				}()
			}
			if err := s.waitForLocks(connections); err != nil {
				return fmt.Errorf("%s: %w", s.name, err)
			}
		}
		if stops {
			for _, s := range sides {
				if err := s.stop(); err != nil {
					return err
				}
			}
			// Miniflux closes its connections at the end, and can still log what that does to the requests.
			expected := slices.DeleteFunc(sides[0].lines(), func(line string) bool {
				return strings.Contains(line, "[API]") || strings.Contains(line, " msg=Unauthorized ")
			})
			count("locked database, end of the log", "", differencesInLines(expected, sides[1].lines()))
		} else {
			for _, exchange := range []exchange{
				{name: "liveness", request: get("/liveness")},
				{name: "no login", request: get("/v1/me")},
				{name: "no page", request: get("/v1x/nothing"), differs: webPages},
				{name: "two slashes", request: get("//v1/me")},
				{name: "OPTIONS", request: bare("OPTIONS", "/v1/me")},
				{name: "readiness", request: get("/readiness")},
				{name: "readyz", request: get("/readyz")},
				{name: "healthcheck", request: get("/healthcheck")},
			} {
				lines, err := compareAnswers(sides, exchange)
				if err != nil {
					return fmt.Errorf("locked database, %s: %w", exchange.name, err)
				}
				count("locked database, "+exchange.name, exchange.differs, lines)
			}
		}
		for at, s := range sides {
			if err := unlocks[at].Rollback(); err != nil {
				return err
			}
			for range requests {
				if status := <-statuses[at]; status != http.StatusOK && !stops {
					return fmt.Errorf("%s answers a request that waited with %d", s.name, status)
				}
			}
			if stops {
				if err := s.start(nil); err != nil {
					return err
				}
			}
		}
		count("locked database, log afterwards", "", differencesInLog(sides, false))
	}
	return nil
}

// compareLateAnswers lets the database take longer than HTTP_SERVER_TIMEOUT. No client may get the answer then.
func compareLateAnswers(sides []*side, count func(name, differs string, lines []string)) error {
	for _, s := range sides {
		if err := s.start([]string{"HTTP_SERVER_TIMEOUT=1", "LOG_LEVEL=debug"}); err != nil {
			return err
		}
		s.lines()
		lock, err := s.store.Begin()
		if err != nil {
			return err
		}
		defer lock.Rollback()
		if _, err := lock.Exec("LOCK TABLE users IN ACCESS EXCLUSIVE MODE"); err != nil {
			return err
		}
		timer := time.AfterFunc(1500*time.Millisecond, func() { lock.Rollback() })
		defer timer.Stop()
		if late, err := s.ask("GET", get("/v1/me", "X-Auth-Token: "+apiKey)); err == nil {
			return fmt.Errorf("%s answers after HTTP_SERVER_TIMEOUT with %d", s.name, late.status)
		}
	}
	count("late answer, log", "", differencesInLog(sides, false))
	for _, s := range sides {
		if err := s.stop(); err != nil {
			return err
		}
	}
	return nil
}

// compareFewFiles starts both programs with a low limit for open files, which Miniflux raises for itself, and connects
// more silent clients than that.
func compareFewFiles(sides []*side, files syscall.Rlimit, count func(name, differs string, lines []string)) error {
	const differs, limit, clients = "the standard library of Blood has no call that raises the limit", 64, 100
	few := files
	few.Cur = limit
	for _, s := range sides {
		if err := syscall.Setrlimit(syscall.RLIMIT_NOFILE, &few); err != nil {
			return err
		}
		if err := errors.Join(s.start(nil), syscall.Setrlimit(syscall.RLIMIT_NOFILE, &files)); err != nil {
			return err
		}
	}
	count("few open files, start of the log", differs, differencesInLog(sides, true))
	var unanswered []string
	for _, s := range sides {
		for range clients {
			connection, err := net.DialTimeout("tcp", s.address, patience)
			if err != nil {
				return err
			}
			defer connection.Close()
		}
		client := http.Client{Timeout: 2 * time.Second}
		if response, err := client.Get("http://" + s.address + "/liveness"); err != nil {
			unanswered = append(unanswered, s.name+" does not answer")
		} else {
			response.Body.Close()
		}
	}
	if len(unanswered) > 0 && unanswered[0] != "ours does not answer" {
		return errors.New(unanswered[0])
	}
	count("few open files, liveness", differs, unanswered)
	for _, s := range sides {
		s.kill()
	}
	return nil
}

// compareHalfRequests tells both programs to stop while a client has sent only a part of its request.
func compareHalfRequests(sides []*side, count func(name, differs string, lines []string)) error {
	for _, half := range []string{"", "GET /liveness HTT"} {
		for _, s := range sides {
			if err := s.start(nil); err != nil {
				return err
			}
			// Miniflux counts whole seconds to see how long a client is silent.
			time.Sleep(time.Until(time.Now().Truncate(time.Second).Add(time.Second)))
			connection, err := net.DialTimeout("tcp", s.address, patience)
			if err != nil {
				return err
			}
			defer connection.Close()
			if _, err := io.WriteString(connection, half); err != nil {
				return err
			}
			// Without this answer, the program may not have seen the other connection yet.
			if _, err := s.ask("GET", get("/liveness")); err != nil {
				return err
			}
			if err := s.stop(); err != nil {
				return err
			}
		}
		count(fmt.Sprintf("stop after %q, log", half), "", differencesInLog(sides, false))
	}
	return nil
}

// waitForLocks returns when this many connections to the database wait for a lock.
func (s *side) waitForLocks(expected int) error {
	waiting := 0
	for start := time.Now(); time.Since(start) < patience; time.Sleep(20 * time.Millisecond) {
		if err := s.store.QueryRow("SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'").Scan(&waiting); err != nil {
			return err
		}
		if waiting >= expected {
			return nil
		}
	}
	return fmt.Errorf("only %d connections wait for the lock", waiting)
}

// compareWithBrokenDatabase takes parts of the tables and then the whole database away, and gives all of it back.
func compareWithBrokenDatabase(admin *sql.DB, sides []*side, count func(name, differs string, lines []string)) error {
	each := func(run func(*side) error) error {
		for _, s := range sides {
			if err := run(s); err != nil {
				return err
			}
		}
		return nil
	}
	ask := func(when string, exchanges []exchange) error {
		for _, exchange := range exchanges {
			lines, err := compareAnswers(sides, exchange)
			if err != nil {
				return err
			}
			count(when+", "+exchange.name, exchange.differs, lines)
		}
		return nil
	}
	query := func(text string) func(*side) error {
		return func(s *side) error {
			_, err := s.store.Exec(text)
			return err
		}
	}
	byKey, byPassword := "X-Auth-Token: "+apiKey, "Authorization: "+basic(adminName, adminPassword)

	if err := each(query("ALTER TABLE users RENAME COLUMN stylesheet TO css")); err != nil {
		return err
	}
	if err := ask("without a column", []exchange{
		{name: "key", request: get("/v1/me", byKey), differs: serverError},
		{name: "password", request: get("/v1/me", byPassword), differs: serverError},
		{name: "healthcheck", request: get("/healthcheck")},
	}); err != nil {
		return err
	}
	if err := each(query("ALTER TABLE users RENAME COLUMN css TO stylesheet")); err != nil {
		return err
	}

	all := []exchange{
		{name: "categories", request: get("/v1/categories", byKey), differs: serverError},
		{name: "counts", request: get("/v1/categories?counts=1", byKey), differs: serverError},
		{name: "new category", request: send("POST", "/v1/categories", `{"title":"new"}`, byKey), differs: serverError},
		{name: "change of a category", request: send("PUT", "/v1/categories/1", `{"title":"All"}`, byKey), differs: serverError},
		{name: "category marked as read", request: bare("PUT", "/v1/categories/1/mark-all-as-read", byKey), differs: serverError},
		{name: "category removed", request: bare("DELETE", "/v1/categories/1", byKey), differs: serverError},
	}
	if err := each(query(`INSERT INTO feeds (id, user_id, category_id, title, feed_url, site_url, checked_at, next_check_at) VALUES (1, 1, 1, 'feed', 'https://example.org/', 'https://example.org/', '2025-01-02', '2025-01-02')`)); err != nil {
		return err
	}
	feeds := []exchange{
		{name: "feeds", request: get("/v1/feeds", byKey), differs: serverError},
		{name: "feed", request: get("/v1/feeds/1", byKey), differs: serverError},
		{name: "feeds of a category", request: get("/v1/categories/1/feeds", byKey), differs: serverError},
		{name: "change of a feed", request: send("PUT", "/v1/feeds/1", `{"feed_url":"https://example.org/new","password":"secret"}`, byKey), differs: serverError},
		{name: "counters", request: get("/v1/feeds/counters", byKey), differs: serverError},
		{name: "feed marked as read", request: bare("PUT", "/v1/feeds/1/mark-all-as-read", byKey), differs: serverError},
		{name: "feed removed", request: bare("DELETE", "/v1/feeds/1", byKey), differs: serverError},
		{name: "icon of a feed", request: get("/v1/feeds/1/icon", byKey), differs: serverError},
		{name: "icon", request: get("/v1/icons/1", byKey), differs: serverError},
	}
	// Each of these makes the requests fail, and at another place.
	for _, part := range []struct {
		name, away, back string
		exchanges        []exchange
	}{
		{"without the titles of categories", "ALTER TABLE categories RENAME COLUMN title TO name", "ALTER TABLE categories RENAME COLUMN name TO title", all[:5]},
		{"without categories", "ALTER TABLE categories RENAME TO groups", "ALTER TABLE groups RENAME TO categories", all},
		{"without the categories of feeds", "ALTER TABLE feeds RENAME COLUMN category_id TO group_id", "ALTER TABLE feeds RENAME COLUMN group_id TO category_id", []exchange{all[1], all[4]}},
		{"without changes of entries", "ALTER TABLE entries RENAME COLUMN changed_at TO edited_at", "ALTER TABLE entries RENAME COLUMN edited_at TO changed_at", all[4:5]},
		{"with categories that stay", `CREATE FUNCTION keep() RETURNS trigger LANGUAGE plpgsql AS $$BEGIN RAISE EXCEPTION 'it stays'; END$$;
			CREATE TRIGGER keep BEFORE INSERT OR UPDATE OR DELETE ON categories FOR EACH ROW EXECUTE FUNCTION keep()`, "DROP FUNCTION keep() CASCADE", []exchange{all[2], all[3], all[5]}},
		{"without feeds", "ALTER TABLE feeds RENAME TO sources", "ALTER TABLE sources RENAME TO feeds", slices.Concat(feeds[:4], feeds[5:])},
		{"without the last column of feeds", "ALTER TABLE feeds RENAME COLUMN gotify_token TO token", "ALTER TABLE feeds RENAME COLUMN token TO gotify_token", feeds[:4]},
		{"without the order of feeds", "ALTER TABLE feeds RENAME COLUMN parsing_error_count TO mistakes", "ALTER TABLE feeds RENAME COLUMN mistakes TO parsing_error_count", feeds[:4]},
		{"without entries", "ALTER TABLE entries RENAME TO articles", "ALTER TABLE articles RENAME TO entries", []exchange{feeds[2], feeds[4], feeds[5]}},
		{"without the content of icons", "ALTER TABLE icons RENAME COLUMN content TO data", "ALTER TABLE icons RENAME COLUMN data TO content", feeds[7:]},
		{"without the categories for feeds", "ALTER TABLE categories RENAME TO groups", "ALTER TABLE groups RENAME TO categories", []exchange{
			{name: "feeds", request: get("/v1/feeds", byKey), differs: serverError},
		}},
		{"with feeds that stay", `CREATE FUNCTION keep() RETURNS trigger LANGUAGE plpgsql AS $$BEGIN RAISE EXCEPTION 'it stays'; END$$;
			CREATE TRIGGER keep BEFORE INSERT OR UPDATE OR DELETE ON feeds FOR EACH ROW EXECUTE FUNCTION keep()`, "DROP FUNCTION keep() CASCADE", []exchange{feeds[3], feeds[6]}},
	} {
		if err := each(query(part.away)); err != nil {
			return err
		}
		if err := ask(part.name, part.exchanges); err != nil {
			return err
		}
		if err := each(query(part.back)); err != nil {
			return err
		}
	}

	if err := each(query("DELETE FROM feeds")); err != nil {
		return err
	}

	allow := func(answer string) func(*side) error {
		return func(s *side) error {
			name := "w_srv_compare_" + s.name
			if _, err := admin.Exec("ALTER DATABASE " + name + " WITH ALLOW_CONNECTIONS " + answer); err != nil {
				return err
			}
			// Our own connections would be ended too, and the next query would fail or not, depending on the time.
			s.store.SetMaxIdleConns(0)
			defer s.store.SetMaxIdleConns(2)
			_, err := admin.Exec("SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = $1", name)
			return err
		}
	}
	if err := each(allow("false")); err != nil {
		return err
	}
	if err := ask("without a database", []exchange{
		{name: "healthcheck", request: get("/healthcheck")},
		{name: "readyz", request: get("/readyz")},
		{name: "liveness", request: get("/liveness")},
		{name: "password", request: get("/v1/me", byPassword)},
		{name: "key", request: get("/v1/me", byKey), differs: serverError},
	}); err != nil {
		return err
	}
	if err := each(allow("true")); err != nil {
		return err
	}
	return ask("with the database again", []exchange{
		{name: "healthcheck", request: get("/healthcheck")},
		{name: "key", request: get("/v1/me", byKey)},
	})
}

// differencesInLog compares the new lines of both logs. Our program answers before it writes the lines about a request, so
// this waits until there are as many as in the log of Miniflux, or only shortly if there may be fewer or more.
func differencesInLog(sides []*side, mayDiffer bool) []string {
	wait := 10 * time.Second
	if mayDiffer {
		wait = 0
		time.Sleep(200 * time.Millisecond)
	}
	expected, actual := sides[0].lines(), sides[1].lines()
	for start := time.Now(); len(comparable(actual)) < len(comparable(expected)) && time.Since(start) < wait; time.Sleep(time.Millisecond) {
		actual = append(actual, sides[1].lines()...)
	}
	return differencesInLines(expected, actual)
}

// comparable returns the lines that have to be in both logs, without what differs each time.
func comparable(lines []string) []string {
	var out []string
	for _, line := range lines {
		if match := databaseError.FindStringSubmatch(line); match != nil {
			line = match[1]
		}
		if match := executionTime.FindStringSubmatch(line); match != nil {
			if took, err := time.ParseDuration(match[2]); err == nil && took.String() == match[2] {
				line = match[1] + "known"
			}
		}
		if match := timeBefore.FindStringSubmatch(line); match != nil {
			if at, err := time.Parse(time.RFC3339, match[2]); err == nil && time.Since(at).Abs() < time.Hour {
				line = match[1] + now + at.Format("Z07:00")
			}
		}
		if !otherLines.MatchString(line) {
			out = append(out, line)
		}
	}
	return out
}

// differencesInLines compares the lines. Only the words about a lost database may be others.
func differencesInLines(expected, actual []string) []string {
	expected, actual = comparable(expected), comparable(actual)
	// Our program does not know the address of a client, and may not claim to.
	for at, line := range expected {
		expected[at] = failedChange.ReplaceAllString(clientAddress.ReplaceAllString(line, `client_ip=""`), "$1:")
	}
	for at, line := range actual {
		actual[at] = failedChange.ReplaceAllString(line, "$1:")
	}
	var out []string
	for at := range max(len(expected), len(actual)) {
		line := func(lines []string) string {
			if at < len(lines) {
				return lines[at]
			}
			return "nothing"
		}
		if line(expected) != line(actual) {
			out = append(out, inLogOfMiniflux+line(expected)+inOurLog+line(actual))
		}
	}
	return out
}

const (
	inLogOfMiniflux = "Miniflux: "
	inOurLog        = "\n  ours:     "
)

// otherLines are about the readers of feeds and the proxies of Miniflux, about the icons and the steps with a feed that only Miniflux has in
// its log, and about the one mistake here that only our program tells.
var otherLines = regexp.MustCompile(`^level=DEBUG msg="(?:Starting background scheduler|Worker started|Worker pool shut down|Shutting down worker pool)|` +
	`^level=DEBUG msg="(?:Begin icon discovery process|Unable to fetch the feed's icon|Unable to fetch icons from HTML document|Fetching default icon|Searching icons? (?:URL in|from) HTML document|Searched icon from HTML document|Downloading icon|Unable to find feed icon|No icon found)|` +
	`^level=DEBUG msg="(?:Making outgoing request|Request response|Filter rules|Processing entry|Entry is blocked by filter rules|Entry matches (?:regex|filter) rule|Skip reading time estimation for this user|Rewrit(?:e rules applied|ing entry URL)|Cannot find search and replace terms for replace rule)|` +
	`^level=INFO msg="Initializing proxy rotation"|^level=DEBUG msg="Unable to (?:parse date from|build absolute URL for|resolve absolute URL for)|^level=ERROR msg="store: unable to fetch user: driver: bad connection"$`)

var clientAddress = regexp.MustCompile(`\bclient_ip=\S+`)

// Only some of our lines about a feed that could not be changed have its address as well as its number.
var failedChange = regexp.MustCompile(`(unable to update feed #\d+) \([^ ]*\):`)

var executionTime = regexp.MustCompile(`^(.* request\.execution_time=)(\S+)$`)

var timeBefore = regexp.MustCompile(`^(.* before=)(\S+)$`)

var nextCheck = regexp.MustCompile(`^(.* new_next_check_at=)(\S+)$`)

var databaseError = regexp.MustCompile(`^(.*) error="(?:store: unable to fetch user: )?(?:driver|pq|read|write|dial|EOF|unexpected)[^"]*`)

// get returns a request without a body.
func get(path string, headers ...string) string { return bare("GET", path, headers...) }

func bare(method, path string, headers ...string) string {
	return method + " " + path + " HTTP/1.1\r\n" + strings.Join(append([]string{"Host: localhost", "Connection: close"}, headers...), "\r\n") + "\r\n\r\n"
}

func withBody(method, path string, size int, headers ...string) string {
	return bare(method, path, append(headers, fmt.Sprintf("Content-Length: %d", size))...) + strings.Repeat("a", size)
}

func basic(name, password string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(name+":"+password))
}

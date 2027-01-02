package main

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

var refusedClient = regexp.MustCompile(`No user found with the provided API key.* client_ip="" user_agent=(\S+)`)

// checkClients makes sure that our program answers each client when many are connected at once. The log has to name the
// User-Agent header of each.
func checkClients(s *side) error {
	const clients, rounds, pipelined = 60, 5, 3
	_, port, err := net.SplitHostPort(s.address)
	if err != nil {
		return err
	}
	// Without a host, the program takes both kinds of addresses. Go reads a port with a sign.
	if err := s.start([]string{"PORT=+" + port}); err != nil {
		return err
	}
	s.lines()
	var group sync.WaitGroup
	failures := make(chan error, clients)
	for number := range clients {
		group.Go(func() {
			ip := []string{"127.0.0.1", "::1"}[number%2]
			// Some clients connect again each time, so that the sockets of others get new owners.
			if err := askAs(ip, port, rounds, pipelined, number%3 == 0); err != nil {
				failures <- err
			}
		})
	}
	group.Wait()
	close(failures)
	for err := range failures {
		return err
	}
	if err := s.stop(); err != nil {
		return err
	}
	found := map[string]int{}
	for _, line := range s.lines() {
		match := refusedClient.FindStringSubmatch(line)
		if match == nil {
			continue
		}
		found[match[1]]++
	}
	for _, ip := range []string{"127.0.0.1", "::1"} {
		if expected := clients / 2 * rounds * pipelined; found[ip] != expected {
			return fmt.Errorf("%s logs %d of %d requests from %s", s.name, found[ip], expected, ip)
		}
	}
	return nil
}

// checkLogins fills our program with passwords that take long to check, while it may only use one connection to the
// database. Nobody else may have to wait for that.
func checkLogins(s *side) error {
	// With few processors, these are more than are checked at the same time. Half of them leave time to a slow machine.
	const logins = 16
	if err := s.start([]string{"DATABASE_MAX_CONNS=1"}); err != nil {
		return err
	}
	var group sync.WaitGroup
	var done atomic.Int64
	for range logins {
		group.Go(func() {
			s.ask("GET", get("/v1/me", "Authorization: "+basic("slow", "wrong")))
			done.Add(1)
		})
	}
	// They are checked by now.
	time.Sleep(100 * time.Millisecond)
	for _, request := range []string{get("/v1/me", "X-Auth-Token: "+apiKey), get("/readiness"), get("/liveness")} {
		answer, err := s.ask("GET", request)
		if err != nil {
			return err
		}
		if answer.status != http.StatusOK || done.Load() > logins/2 {
			return fmt.Errorf("%s answers with %d after %d of the logins before: %.30q", s.name, answer.status, done.Load(), request)
		}
	}
	group.Wait()
	return s.stop()
}

// startWithPipe starts the program with a pipe for its log, whose other end it returns.
func (s *side) startWithPipe(extra ...string) (*os.File, error) {
	reader, writer, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer writer.Close()
	return reader, s.run(extra, writer)
}

// startWithFullPipe is like startWithPipe, but a write fails when the pipe is full, in place of waiting.
func (s *side) startWithFullPipe(extra ...string) (*os.File, error) {
	reader, writer, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer writer.Close()
	if err := s.run(extra, writer); err != nil {
		return nil, err
	}
	// Both programs share this with the end that is open here. Starting a program sets it back, so it comes after that.
	return reader, syscall.SetNonblock(int(writer.Fd()), true)
}

// refuseMany sends requests with a wrong key and a long User-Agent header from several clients at once, and returns how
// many lines they are in the log.
func (s *side) refuseMany(requests int) (int, error) {
	const clients = 20
	var group sync.WaitGroup
	failures := make(chan error, clients)
	for range clients {
		group.Go(func() {
			for range requests / clients {
				if answer, err := s.ask("GET", get("/v1/me", "X-Auth-Token: wrong", longAgent)); err != nil || answer.status != http.StatusUnauthorized {
					failures <- fmt.Errorf("%s answers a wrong key with %d: %v", s.name, answer.status, err)
					return
				}
			}
		})
	}
	group.Wait()
	close(failures)
	return requests * len(refusedLines), <-failures
}

var (
	agent     = strings.Repeat("a", 1000)
	longAgent = "User-Agent: " + agent
	// refusedLines are what the log says about each of these requests.
	refusedLines = []string{
		`level=WARN msg="[API] No user found with the provided API key" authentication_failed=true client_ip="" user_agent=` + agent + ` request_uri=/v1/me`,
		`level=WARN msg=Unauthorized client_ip="" request.method=GET request.uri=/v1/me request.user_agent=` + agent + ` response.status_code=401`,
	}
	lostLines = regexp.MustCompile(`^level=WARN msg="Lines of the log are lost because they could not be written in time" count=(\d+)$`)
)

// readLog reads the log to its end, and returns how many lines there are about refused requests, and how many are lost.
func readLog(log io.Reader, pause time.Duration) (refused, lost int, err error) {
	var content []byte
	for part := make([]byte, 64<<10); ; time.Sleep(pause) {
		count, err := log.Read(part)
		content = append(content, part[:count]...)
		if err == io.EOF {
			break
		}
		if err != nil {
			return 0, 0, err
		}
	}
	for line := range strings.Lines(string(content)) {
		line = strings.TrimSuffix(line, "\n")
		if match := lostLines.FindStringSubmatch(line); match != nil {
			count, err := strconv.Atoi(match[1])
			if err != nil {
				return 0, 0, err
			}
			lost += count
		} else if slices.Contains(refusedLines, line) {
			refused++
		} else if strings.Contains(line, "aaa") || !strings.HasPrefix(line, "level=INFO ") {
			return 0, 0, fmt.Errorf("a broken line in the log: %.300q", line)
		}
	}
	return refused, lost, nil
}

// checkSlowReader makes sure that all lines arrive when the log is read slowly and the program has to stop meanwhile.
func checkSlowReader(s *side) error {
	for _, place := range []string{"stderr", "stdout", "stderr that does not wait"} {
		start := s.startWithPipe
		if place == "stderr that does not wait" {
			start = s.startWithFullPipe
		}
		log, err := start("LOG_FILE=" + strings.Fields(place)[0])
		if err != nil {
			return err
		}
		defer log.Close()
		type result struct {
			refused, lost int
			err           error
		}
		read := make(chan result, 1)
		go func() {
			refused, lost, err := readLog(log, 80*time.Millisecond)
			read <- result{refused, lost, err}
		}()
		// All of these lines fit into the queue, and reading them takes longer than the program waits for a silent reader.
		expected, err := s.refuseMany(1600)
		if err != nil {
			return err
		}
		if err := s.stop(); err != nil {
			return err
		}
		if got := <-read; got.err != nil || got.refused != expected || got.lost != 0 {
			return fmt.Errorf("%s: a slow reader gets %d lines of %d from %s, and %d are lost: %v", s.name, got.refused, expected, place, got.lost, got.err)
		}
	}
	return nil
}

// checkMissingReader makes sure that our program goes on when nobody reads its log, and that it tells later how much of
// it is lost.
func checkMissingReader(s *side) error {
	for _, comesBack := range []bool{true, false} {
		log, err := s.startWithPipe()
		if err != nil {
			return err
		}
		defer log.Close()
		// More than the queue has room for.
		expected, err := s.refuseMany(2400)
		if err != nil {
			return err
		}
		if answer, err := s.ask("GET", get("/liveness")); err != nil || answer.status != http.StatusOK {
			return fmt.Errorf("%s answers /liveness with %d: %v", s.name, answer.status, err)
		}
		if !comesBack {
			if err := s.stop(); err != nil {
				return err
			}
			continue
		}
		stopped := make(chan error, 1)
		go func() { stopped <- s.stop() }()
		refused, lost, err := readLog(log, 0)
		if err != nil {
			return err
		}
		if err := <-stopped; err != nil {
			return err
		}
		if lost == 0 || refused+lost != expected {
			return fmt.Errorf("%s writes %d lines of %d and says that %d are lost", s.name, refused, expected, lost)
		}
	}
	return nil
}

// bodySize is more than any page reads, and bodyHeaders are those of clients that may not come in.
const bodySize = 8 << 20

var bodyHeaders = []string{"X-Other: none", "X-Auth-Token: wrong"}

// checkMemory sends large bodies from several clients at once, which must not fill the memory.
func checkMemory(s *side) error {
	// loginLimit is less than a third of what the largest bodies need, and far more than the rest does. Our program keeps
	// those until it has checked the login. nothingLimit is for bodies that it may not keep at all: less than the shortest
	// of them need, and more than the connections do.
	const clients, loginLimit, nothingLimit = 20, 50 << 20, 3 << 20
	// settingsSize is what our program takes for settings.
	const settingsSize = 1 << 20
	// skippedSize is what Go reads of a body without an answer that needs it.
	const skippedSize = 1 << 18
	const kind, wrongKey = "Content-Type: application/json", "X-Auth-Token: wrong"
	// All are without their ends, so that the program goes on waiting for them.
	announced := func(path string, size int, header string) string {
		return strings.TrimSuffix(withBody("POST", path, size, header, kind), "a")
	}
	inPieces := func(path, piece string) string {
		return bare("POST", path, wrongKey, kind, "Transfer-Encoding: chunked") + strings.Repeat(piece, settingsSize/len(piece))
	}
	small, extended := "1\r\na\r\n", "1;"+strings.Repeat("x", 1000)+"\r\na\r\n"
	large := "10000\r\n" + strings.Repeat("a", 1<<16) + "\r\n"
	for _, asked := range []struct {
		name, request string
		limit         int
	}{
		{"no login", announced("/v1/me", bodySize, "X-Other: none"), nothingLimit},
		{"no login, page with a body", announced("/v1/users", bodySize, "X-Other: none"), nothingLimit},
		{"no login, page for categories", announced("/v1/categories", bodySize, "X-Other: none"), nothingLimit},
		{"check of the database", announced("/readyz", bodySize, "X-Other: none"), nothingLimit},
		{"check of the database, short body", announced("/readyz", skippedSize, "X-Other: none"), nothingLimit},
		{"check of the database, large pieces", inPieces("/readyz", large), nothingLimit},
		{"check of the database, small pieces", inPieces("/%72eadyz", small), nothingLimit},
		{"no login that can work", announced("/v1/api-keys", bodySize, "Authorization: Basic wrong"), nothingLimit},
		{"wrong key", announced("/v1/me", bodySize, wrongKey), loginLimit},
		{"wrong key, page with a body", announced("/v1/api-keys", bodySize, wrongKey), loginLimit},
		{"wrong key, body at the limit", announced("/v1/api-keys", settingsSize, wrongKey), loginLimit},
		{"wrong key, page for categories", announced("/v1/categories", bodySize, wrongKey), loginLimit},
		{"wrong key, page for categories, body at the limit", announced("/v1/categories", settingsSize, wrongKey), loginLimit},
		{"wrong key, small pieces", inPieces("/v1/me", small), loginLimit},
		{"wrong key, pieces with extensions", inPieces("/v1/me", extended), loginLimit},
		{"wrong key, large pieces", inPieces("/v1/me", large), loginLimit},
		{"wrong key, page with a body, small pieces", inPieces("/v1/api-keys", small), loginLimit},
		{"wrong key, page with a body, pieces with extensions", inPieces("/v1/api-keys", extended), loginLimit},
		{"wrong key, page with a body, large pieces", inPieces("/v1/api-keys", large), loginLimit},
		{"wrong key, escaped page", announced("/v1/%6De", bodySize, wrongKey), loginLimit},
		{"wrong key, escaped page with a body", announced("/v1/api%2Dkeys", bodySize, wrongKey), loginLimit},
		{"wrong key, escaped page with a body at the limit", announced("/v1/api%2Dkeys", settingsSize, wrongKey), loginLimit},
		{"wrong key, escaped page with a body, small pieces", inPieces("/v1/%61pi-keys", small), loginLimit},
		{"wrong key, escaped page with a body, pieces with extensions", inPieces("/v1/%61pi-keys", extended), loginLimit},
		{"wrong key, escaped page with a body, large pieces", inPieces("/v1/%61pi-keys", large), loginLimit},
	} {
		if err := s.start(nil); err != nil {
			return err
		}
		before, err := s.memory()
		if err != nil {
			return err
		}
		var connections []net.Conn
		for range clients {
			connection, err := net.DialTimeout("tcp", s.address, patience)
			if err != nil {
				return err
			}
			defer connection.Close()
			connection.SetDeadline(time.Now().Add(patience))
			connections = append(connections, connection)
			// A server that does not want the body can close the connection.
			io.WriteString(connection, asked.request)
		}
		after, err := s.memory()
		if err != nil {
			return err
		}
		if after-before > asked.limit {
			return fmt.Errorf("%s keeps the bodies of clients in memory (%s): %d MiB more", s.name, asked.name, (after-before)>>20)
		}
		for _, connection := range connections {
			connection.Close()
		}
		if err := s.stop(); err != nil {
			return err
		}
	}
	return nil
}

// checkEarlyAnswers makes sure that a client can read the answer to a large body that our program does not read. With
// Miniflux, the connection sometimes breaks before that.
func checkEarlyAnswers(s *side) error {
	if err := s.start(nil); err != nil {
		return err
	}
	for range 20 {
		for _, header := range bodyHeaders {
			request, err := http.NewRequest("POST", "http://"+s.address+"/v1/me", bytes.NewReader(make([]byte, bodySize)))
			if err != nil {
				return err
			}
			name, value, _ := strings.Cut(header, ": ")
			request.Header.Set(name, value)
			response, err := (&http.Transport{DisableKeepAlives: true}).RoundTrip(request)
			if err != nil {
				return fmt.Errorf("%s does not let a client with %q read the answer: %w", s.name, header, err)
			}
			response.Body.Close()
		}
	}
	return s.stop()
}

// memory returns how many bytes of the memory the program uses.
func (s *side) memory() (int, error) {
	output, err := exec.Command("ps", "-o", "rss=", "-p", strconv.Itoa(s.command.Process.Pid)).Output()
	if err != nil {
		return 0, err
	}
	kibibytes, err := strconv.Atoi(strings.TrimSpace(string(output)))
	return kibibytes << 10, err
}

func askAs(ip, port string, rounds, pipelined int, again bool) error {
	request := "GET /v1/me HTTP/1.1\r\nHost: localhost\r\nX-Auth-Token: wrong\r\nUser-Agent: " + ip + "\r\n\r\n"
	var connection net.Conn
	var reader *bufio.Reader
	for range rounds {
		if connection == nil {
			var err error
			if connection, err = net.DialTimeout("tcp", net.JoinHostPort(ip, port), patience); err != nil {
				return err
			}
			connection.SetDeadline(time.Now().Add(patience))
			reader = bufio.NewReader(connection)
		}
		if _, err := io.WriteString(connection, strings.Repeat(request, pipelined)); err != nil {
			return err
		}
		for range pipelined {
			response, err := http.ReadResponse(reader, nil)
			if err != nil {
				return err
			}
			if _, err := io.Copy(io.Discard, response.Body); err != nil {
				return err
			}
			if response.StatusCode != http.StatusUnauthorized {
				return fmt.Errorf("a wrong key gets the status %d", response.StatusCode)
			}
		}
		if again {
			connection.Close()
			connection = nil
		}
	}
	if connection != nil {
		return connection.Close()
	}
	return nil
}

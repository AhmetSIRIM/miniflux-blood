package main

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/rand/v2"
	"net"
	"net/url"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/AhmetSIRIM/miniflux-blood/cmd/internal/programs"
)

// secret, or its start, is a part of every password here. No message may show it. It is
// long because a broken address can hold only pieces of it.
const secret = "geheimnisumwoben"

// showsSecret looks for short pieces, which are in no other word of a message.
func showsSecret(message string) bool {
	for i := range len(secret) - 3 {
		if strings.Contains(message, secret[i:i+4]) {
			return true
		}
	}
	return false
}

// address is a value of DATABASE_URL, and variables of PostgreSQL next to it. PORT
// stands for the port of the listening server. A variable without a value is taken away.
type address struct {
	text      string
	variables []string
}

var addresses = []address{
	{"user=ada password=geheim dbname=miniflux", nil},
	{"user=ada password='geheim word' dbname='a b'", nil},
	{`user=ada password='geheim\'\\"' dbname=miniflux`, nil},
	{`user=ada password=geheim\ word\\ dbname=miniflux`, nil},
	{"  user = ada\tpassword\n=\r\ngeheim  ", nil},
	{"user=ada\u00a0password=geheim\u2003dbname=x", nil},
	{"user= password=geheim", nil},
	{"user='' password=geheim", []string{"PGUSER=ada"}},
	{"user=ada password=geheim=geheim", nil},
	{"user=ada user=eva password=geheim password=geheim2", nil},
	{"user=ada password=geheim database=one dbname=two", nil},
	{"user=ada password=geheim dbname=two database=one", nil},
	{"user=ada password=geheim word", nil},
	{"user=ada password='geheim", nil},
	{`user=ada password=geheim\`, nil},
	{`user=ada password='geheim\`, nil},
	{"user=ada password=geheim =x", nil},
	{"user=ada password=geheim host=127.0.0.1 port=PORT", nil},
	{"user=ada password=geheim port=PORT port=", nil},
	{"user=ada password=geheim port=x", nil},
	{"user=ada password=geheim port=65536", nil},
	{"user=ada password=geheim search_path=a,b work_mem='1 MB'", nil},
	{`user=ada password=geheim search_path='"a b",\\c\'' other.name='Ü 漢'`, nil},
	{"user=ada password=geheim options='-c search_path=a -c work_mem=1MB' work_mem=2MB", nil},
	{`user=ada password=geheim options='-c search_path=a\\' work_mem=2MB`, nil},
	{"user=ada password=geheim application_name=one fallback_application_name=two", nil},
	{"user=ada password=geheim fallback_application_name='two words'", nil},
	{"user=ada password=geheim application_name=", []string{"PGAPPNAME=env"}},
	{"user=ada password=geheim connect_timeout=5", nil},
	{"user=ada password=geheim connect_timeout=x", nil},
	{"user=ada password=geheim connect_timeout=-1", nil},
	{"user=ada password=geheim client_encoding=UTF8", nil},
	{"user=ada password=geheim client_encoding='utf-8'", nil},
	{"user=ada password=geheim client_encoding=latin1", nil},
	{"user=ada password=geheim datestyle='ISO, MDY'", nil},
	{"user=ada password=geheim datestyle=ISO", nil},
	{"user=ada password=geheim binary_parameters=yes", nil},
	{"user=ada password=geheim binary_parameters=maybe", nil},
	{"user=ada password=geheim target_session_attrs=any load_balance_hosts=disable", nil},
	{"user=ada password=geheim target_session_attrs=all", nil},
	{"user=ada password=geheim sslmode=Disable", nil},
	{"user=ada password=geheim sslmode=", nil},
	{"user=ada password=geheim min_protocol_version=3.0 max_protocol_version=latest", nil},
	{"user=ada password=geheim max_protocol_version=4", nil},
	{"user=ada password=geheim tz=UTC geqo=off timezone=UTC", nil},
	{"user=ada password=geheim work-mem=1MB", nil},
	{"user=ada password=geheim\xff", nil},
	{"user=ada password=geheim options='-c a=b \\\\'", nil},
	{`user=ada password=geheim options='-c a=b\\ \\'`, nil},
	{"user=ada password=geheim options='-c a=b\t\\\\'", nil},
	{`user=ada password=geheim options='-c a=b\\\\ \\'`, nil},
	{"user=ada password=geheim options=geheimnis", nil},
	{"user=ada password=geheim options='-c geheimnis'", nil},
	{"user=ada password=very geheim=word", nil},
	{"user=ada password=geheim port=+PORT", nil},
	{"user='a\tb' password=geheim", nil},
	{"user=ada password=geheim dbname='a\nb'", nil},
	{"user=ada password=geheim application_name='a\x7fb'", nil},
	{"user='' password=geheim", nil},
	{"user=ada password=geheim target_session_attrs=primary", nil},
	{"user=ada password=geheim min_protocol_version=3.2", nil},
	{"user=ada password=geheim min_protocol_version=3.2 max_protocol_version=latest", nil},
	{"user=ada password=geheim min_protocol_version=latest max_protocol_version=3.2", nil},
	{"user=ada password=geheim sslrootcert=system", nil},
	{"user=ada password=geheim sslnegotiation=direct", nil},
	{"user=ada password=geheim sslinline=1 sslsni=0 ssl_max_protocol_version=TLSv1.2", nil},
	{"user=ada password=geheim sslmode=prefer sslnegotiation=direct", nil},
	{"user=ada password=geheim sslmode=prefer", nil},
	{"user=ada password=geheim sslmode=prefer sslcert=FOLDER/missing", nil},
	{"user=ada password=geheim sslmode=allow", nil},
	{"user=ada password=geheim sslmode=require", []string{"PGHOSTADDR"}},
	{"user=ada password=geheim sslmode=require", nil},
	{"user=ada password=geheim sslmode=verify-ca", nil},
	{"user=ada password=geheim sslmode=verify-full hostaddr=127.0.0.1", nil},
	{"user=ada password=geheim sslmode=prefer sslrootcert=/dev/null", nil},
	{"user=ada password=geheim sslmode=verify-full host=localhost", nil},
	{"user=ada password=geheim sslmode=require sslrootcert=system", nil},
	{"user=ada password=geheim sslmode=require sslrootcert=FOLDER/missing", nil},
	{"user=ada password=geheim sslmode=verify-full sslrootcert=FOLDER/missing", nil},
	{"user=ada password=geheim sslmode=require sslinline=1", nil},
	{"user=ada password=geheim sslmode=require sslsni=0", nil},
	{"user=ada password=geheim sslmode=require sslnegotiation=direct", nil},
	{"user=ada password=geheim sslmode=require ssl_max_protocol_version=TLSv1.2", nil},
	{"user=ada password=geheim sslmode=require sslcert=FOLDER/passwords", nil},
	{"user=ada password=geheim", []string{"PGSSLMODE"}},
	{"user=ada password=geheim", []string{"PGHOSTADDR"}},
	{"user=ada password=geheim host=", []string{"PGHOSTADDR"}},
	{"user=ada password=geheim", []string{"PGHOSTADDR", "PGHOST="}},
	{"user=ada password=geheim host=localhost", []string{"PGHOSTADDR", "PGHOST=/tmp"}},
	{"postgres://ada:geheim@/miniflux", []string{"PGHOSTADDR"}},
	{"postgres://ada:geheim@127.0.0.1/miniflux", []string{"PGHOSTADDR"}},
	{"postgres://ada:geheim@127.0.0.1:PORT/miniflux", []string{"PGHOSTADDR", "PGPORT=1"}},
	{"user=ada dbname=miniflux host=", []string{"PGHOSTADDR", "PGPASSFILE=FOLDER/passwords"}},
	{"user=ada password=geheim", []string{"USER"}},
	{"password=geheim", []string{"USER"}},
	{"user=ada dbname=miniflux", []string{"PGSERVICE=one", "PGSERVICEFILE=FOLDER/services"}},
	{"user=ada dbname=miniflux service=two", []string{"PGSERVICEFILE=FOLDER/services"}},
	{"user=ada dbname=miniflux service=three", []string{"PGSERVICEFILE=FOLDER/services"}},
	{"user=ada dbname=miniflux service=four", []string{"PGSERVICEFILE=FOLDER/services"}},
	{"user=ada password=geheim service=five", []string{"PGSERVICEFILE=FOLDER/services"}},
	{"user=ada password=geheim service=one", []string{"PGSERVICEFILE=FOLDER/missing"}},
	{"user=ada password=geheim service=one", nil},
	{"user=ada password=geheim work_mem=", nil},
	{"postgres://ada:geheim@localhost/miniflux?a=%FF", nil},
	{"host=/tmp user=ada password=geheim", nil},
	{"host=@socket user=ada password=geheim", nil},
	{"host=127.0.0.1,127.0.0.1 user=ada password=geheim", nil},
	{"host=127.0.0.1,127.0.0.1 user=ada password=geheim", []string{"PGHOSTADDR"}},
	{"postgres://ada:geheim@localhost/miniflux", nil},
	{"postgresql://ada:geheim@localhost:PORT/miniflux?application_name=x", nil},
	{"postgres://ada:geheim%20%27%5C%22%25@localhost/a%20b", nil},
	{"postgres://ada:geheim+x@localhost/a+b?search_path=a+b%2Bc", nil},
	{"postgres://ada:geheim:x@localhost/a/b", nil},
	{"postgres://ada:geheim@/miniflux?host=localhost&port=PORT", nil},
	{"postgres://localhost/miniflux?user=ada&password=geheim", nil},
	{"postgres://eva:geheim@localhost/miniflux?user=ada&user=b&dbname=other", nil},
	{"postgres://ada:geheim@[::1]:PORT/miniflux", nil},
	{"postgres://ada@localhost/miniflux", []string{"PGPASSWORD=geheim env"}},
	{"postgres://ada:@localhost/miniflux", []string{"PGPASSWORD=geheim env"}},
	{"postgres://ada:geheim@localhost", []string{"PGDATABASE=env"}},
	{"postgres://ada:geheim@localhost/", []string{"PGDATABASE=env"}},
	{"postgres://ada:geheim%zz@localhost/miniflux", nil},
	{"postgres://ada:geheim@local host/miniflux", nil},
	{"postgres://ada:geheim@localhost/miniflux?a=%zz&b=c", nil},
	{"postgres://ada:geheim@localhost/miniflux?a;b=c", nil},
	{"postgres://ada:geheim@localhost/miniflux#part", nil},
	{"postgres://ada:geheim#x@localhost/miniflux", nil},
	{"postgres://ada:geheim@localhost/miniflux?a%20b=c", nil},
	{"postgres://ada:geheim@localhost:/miniflux", nil},
	{"postgres://ada:geheim@localhost:x/miniflux", nil},
	{"postgres:///miniflux", []string{"PGUSER=ada", "PGPASSWORD=geheim"}},
	{"postgres://", []string{"PGUSER=ada", "PGPASSWORD=geheim"}},
	{"Postgres://ada:geheim@localhost/miniflux", nil},
	{"mysql://ada:geheim@localhost/miniflux", nil},
	{"password=geheim", nil},
	{"password=geheim", []string{"PGUSER=env", "PGDATABASE=env db", "PGAPPNAME=env app", "PGOPTIONS=-c work_mem=1MB"}},
	{"user=ada password=geheim", []string{"PGPORT=x"}},
	{"user=ada password=geheim port=PORT", []string{"PGPORT="}},
	{"user=ada password=geheim", []string{"PGREQUIRESSL=1"}},
	{"user=ada password=geheim", []string{"PGCHANNELBINDING="}},
	{"user=ada password=geheim", []string{"PGGEQO=off", "PGTZ=Europe/Berlin", "PGUNKNOWN=x"}},
	{"user=ada password=geheim", []string{"PGDATESTYLE=German"}},
	{"user=ada password=geheim", []string{"PGCLIENTENCODING=UTF8", "PGDATESTYLE=ISO, MDY"}},
	{"user=ada password=geheim client_encoding=UTF8 datestyle='ISO, MDY'", []string{"PGCLIENTENCODING=latin1", "PGDATESTYLE=German"}},
	{"user=ada password=geheim", []string{"PGCONNECT_TIMEOUT=x"}},
	{"user=ada password=geheim connect_timeout=5", []string{"PGCONNECT_TIMEOUT=x"}},
	{"user=ada password=geheim", []string{"PGSSLMODE=wrong"}},
	{"user=ada password=geheim sslmode=disable", []string{"PGSSLMODE=require"}},
	{"user=ada dbname=miniflux", []string{"PGPASSFILE=FOLDER/passwords"}},
	{"user=eva dbname=miniflux", []string{"PGPASSFILE=FOLDER/passwords"}},
	{"user=ada dbname=c:d", []string{"PGPASSFILE=FOLDER/passwords"}},
	{"user=ada dbname=miniflux passfile=FOLDER/open", nil},
	{"user=ada dbname=miniflux passfile=FOLDER/missing", nil},
	{"user=ada password=geheim dbname=miniflux", []string{"PGPASSFILE=FOLDER/passwords"}},
}

const passwords = `# localhost:*:*:ada:geheim comment
localhost:*:miniflux:nobody:geheim 0
too:few:fields
*:*:miniflux:ada:geheim\:\\ 1
localhost:*:c\:d:ada:geheim 2
localhost:*:*:*:geheim 3
`

const services = `
# geheim comment
[one]
password = geheim one
application_name=x
[ two ]
password=geheim
dbname = two
options=-c work_mem=1MB
[three]
password=geheim
search_path=geheim
[four]
geheim
`

// onPurpose are the messages for what ours refuses although lib/pq goes on. Each of them
// has to come up, so none can stay here without a reason.
var onPurpose = map[string]bool{
	// These have a row in docs/differences.md.
	"DATABASE_URL names several servers, which is not supported":                               true,
	"hostaddr next to host is not supported with TLS":                                          true,
	"sslmode=allow is not supported; use verify-full":                                          true,
	"the option min_protocol_version of DATABASE_URL is not supported":                         true,
	"the option ssl_max_protocol_version of DATABASE_URL is not supported":                     true,
	"the option sslsni of DATABASE_URL is not supported":                                       true,
	"sslmode=verify-ca is not supported; use verify-full":                                      true,
	"sslmode=verify-full needs a host, and no hostaddr":                                        true,
	"the file with the authorities for TLS is damaged, or has no certificate that can be used": true,
	"the environment variable DATABASE_URL is no UTF-8 text":                                   true,
	"DATABASE_URL has an escape that is no UTF-8 text":                                         true,
	"cannot connect to the database: control character not allowed in user":                    true,
	"cannot connect to the database: control character not allowed in database":                true,
	"cannot connect to the database: control character not allowed in application_name":        true,
	"cannot connect to the database: refusing cleartext password without TLS":                  true,
	"cannot connect to the database: control character not allowed in options":                 true,
	// This has a row as well if the account of the system is meant. Without one, and for
	// the rest, a real server refuses what lib/pq sends.
	"DATABASE_URL names no user":                           true,
	"DATABASE_URL has a value without a name":              true,
	"DATABASE_URL has a setting with a hyphen in its name": true,
	"the options of DATABASE_URL end with a backslash":     true,
}

// codes are those with which the server refuses everybody, one after the other. With all
// but the first, the message repeats everything that the server got, as real ones do
// with a part of it.
var codes = []string{"28P01", "42704", "22023", "42601", "42602", "58P01", "08P01", "42501", "XX000"}

// compareAddresses gives both programs the same address, and compares what reaches a
// server that only reads.
func (c *comparison) compareAddresses(count int, seed uint64, listen string) error {
	listener, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	defer listener.Close()
	received := make(chan map[string]string, 16)
	var code atomic.Int64
	go answer(listener, received, &code)
	_, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		return err
	}
	folder, err := os.MkdirTemp("", "compare-database")
	if err != nil {
		return err
	}
	defer os.RemoveAll(folder)
	if err := errors.Join(
		os.WriteFile(filepath.Join(folder, "passwords"), []byte(passwords), 0o600),
		os.WriteFile(filepath.Join(folder, "open"), []byte(passwords), 0o644),
		os.WriteFile(filepath.Join(folder, "services"), []byte(services), 0o600),
	); err != nil {
		return err
	}
	account, err := user.Current()
	if err != nil {
		return err
	}
	all := addresses
	random := rand.New(rand.NewPCG(seed, 2))
	for range count {
		all = append(all, madeUp(random))
	}
	// Without the variables of this process, and with an address that no text can change:
	// a broken host never reaches another server.
	base := []string{"HOME=" + folder, "USER=system", "PGHOSTADDR=127.0.0.1", "PGPORT=" + port, "PGSSLMODE=disable"}
	fill := strings.NewReplacer("PORT", port, "FOLDER", folder)
	accepted, refused, purposes := 0, 0, map[string]int{}
	for i, address := range all {
		code.Store(int64(i % len(codes)))
		environment := append([]string{}, base...)
		for _, variable := range address.variables {
			name, value, isSet := strings.Cut(variable, "=")
			for i, other := range environment {
				if strings.HasPrefix(other, name+"=") {
					environment[i] = name + "_UNUSED="
				}
			}
			// The name PGPORT holds the word that stands for the port.
			if isSet {
				environment = append(environment, name+"="+fill.Replace(value))
			}
		}
		environment = append(environment, "DATABASE_URL="+fill.Replace(address.text))
		theirs, _, err := send(c.theirs, environment, received)
		if err != nil {
			return err
		}
		ours, message, err := send(c.ours, environment, received)
		if err != nil {
			return err
		}
		if showsSecret(message) {
			c.report("address %q %q: ours shows the password", address.text, address.variables)
		}
		if theirs == nil {
			refused++
		} else {
			accepted++
		}
		if slices.Contains(address.variables, "USER") && !strings.Contains(address.text, "user=") && theirs["user"] != account.Username {
			c.report("address %q without USER: Miniflux sends %q and not the account of the system", address.text, theirs)
		}
		if theirs != nil && (ours == nil || maps.Equal(ours, onlyTLS)) && onPurpose[message] {
			purposes[message]++
			continue
		}
		if (theirs == nil) != (ours == nil) || !maps.Equal(theirs, ours) {
			c.report("address %q %q: Miniflux sends %q\n  ours %q: %s", address.text, address.variables, theirs, ours, message)
		}
	}
	fmt.Printf("%d addresses, Miniflux takes %d and refuses %d, %d differences so far\n", len(all), accepted, refused, c.differences)
	for message, times := range purposes {
		fmt.Printf("  %d x only ours refuses: %s\n", times, message)
	}
	if accepted == 0 {
		return errors.New("Miniflux takes no address, so nothing is compared")
	}
	for message := range onPurpose {
		if purposes[message] == 0 {
			c.report("no address is refused with %q", message)
		}
	}
	return nil
}

// compareWaiting lets both programs connect to a server that never answers. They wait as
// long as connect_timeout says, and without an end if it says nothing.
func (c *comparison) compareWaiting(listen string) error {
	listener, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	// Connections that nobody accepts stay open, and get no answer.
	defer listener.Close()
	_, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		return err
	}
	// Longer than any limit that a program could have by mistake, such as 5 or 10 seconds.
	const long, slack = 12 * time.Second, 20 * time.Second
	var group sync.WaitGroup
	tries := []struct {
		setting string
		// waits is 0 for a program that never gives up.
		waits time.Duration
	}{{"connect_timeout=2", 2 * time.Second}, {"connect_timeout=11", 11 * time.Second}, {"connect_timeout=0", 0}, {"", 0}}
	for _, try := range tries {
		for _, program := range []string{c.theirs, c.ours} {
			group.Go(func() {
				limit := long
				if try.waits > 0 {
					// The machine can be slow, so a program may take longer than it should.
					limit = try.waits + slack
				}
				command := exec.Command(program, "-migrate")
				command.Env = []string{"DATABASE_URL=host=127.0.0.1 port=" + port + " user=ada password=x sslmode=disable " + try.setting}
				var message strings.Builder
				command.Stdout, command.Stderr = &message, &message
				start := time.Now()
				err := programs.Run(command, limit, func() string { return program })
				_, hasCode := errors.AsType[*exec.ExitError](err)
				waited, isOver := time.Since(start), err == nil || hasCode
				if !isOver && !errors.Is(err, programs.ErrTime) {
					c.report("%s with %q and a silent server: %v", program, try.setting, err)
				} else if isOver != (try.waits > 0) || waited < try.waits || isOver && command.ProcessState.ExitCode() != 1 {
					c.report("%s with %q and a silent server: after %s, %v: %s", program, try.setting, waited, command.ProcessState, message.String())
				}
			})
		}
	}
	group.Wait()
	fmt.Printf("%d ways to wait for a silent server, %d differences so far\n", len(tries), c.differences)
	return nil
}

// compareSessions connects to the real server, which refuses some settings, and is of
// the kind that target_session_attrs asks for or not.
func (c *comparison) compareSessions() error {
	if err := c.create("session", ""); err != nil {
		return err
	}
	defer c.drop("session")
	if got, err := c.migrate(c.theirs, "session"); err != nil || got.code != 0 {
		return fmt.Errorf("the migration fails: %s, %w", c.hide(got.messages), err)
	}
	same := []string{"client_encoding=UTF8"}
	for _, kind := range []string{"any", "read-write", "read-only", "primary", "standby", "prefer-standby"} {
		same = append(same, "target_session_attrs="+kind, "default_transaction_read_only=on&target_session_attrs="+kind)
	}
	refused := []string{
		"options=" + secret, "options=-c%20" + secret, "options=-c%20" + secret + "=1", secret + "=1", "work_mem=" + secret,
		"local_preload_libraries=" + secret, "role=" + secret, "search_path=" + secret + "&DateStyle=" + secret,
	}
	migrate := func(program, setting string) (outcome, error) {
		address, err := url.Parse(c.addressOf("session"))
		if err != nil {
			return outcome{}, err
		}
		address.RawQuery += "&" + setting
		return c.start(program, address.String(), "-migrate")
	}
	codes := map[int]int{}
	for i, setting := range append(slices.Clone(same), refused...) {
		theirs, err := migrate(c.theirs, setting)
		if err != nil {
			return err
		}
		ours, err := migrate(c.ours, setting)
		if err != nil {
			return err
		}
		codes[theirs.code]++
		if theirs.code != ours.code || i < len(same) && theirs.messages != ours.messages {
			c.report("with %s, Miniflux ends with %d: %s\n  ours with %d: %s", setting, theirs.code, theirs.messages, ours.code, ours.messages)
		}
		if i >= len(same) && (theirs.code != 1 || showsSecret(ours.messages)) {
			c.report("with %s, Miniflux ends with %d, and ours says %s", setting, theirs.code, ours.messages)
		}
	}
	fmt.Printf("%d settings for a real server, Miniflux ends with %v, %d differences so far\n", len(same)+len(refused), codes, c.differences)
	return nil
}

// send starts a program and returns what the server got from it, or nil.
func send(program string, environment []string, received <-chan map[string]string) (map[string]string, string, error) {
	got, err := run(program, environment, "-migrate")
	if err != nil {
		return nil, "", err
	}
	if got.code != 1 {
		return nil, "", fmt.Errorf("%s ends with %d although the server refuses everybody: %s", program, got.code, got.messages)
	}
	// The server hands over what it got before it answers. A program can connect again
	// without TLS, and then the last connection counts.
	var values map[string]string
	for {
		select {
		case values = <-received:
		default:
			return values, got.messages, nil
		}
	}
}

// onlyTLS is what the server got from a program that only asked for TLS.
var onlyTLS = map[string]string{"only": "TLS"}

// answer reads who wants to connect, asks for the password, and refuses it. It has no
// TLS.
func answer(listener net.Listener, received chan<- map[string]string, code *atomic.Int64) {
	for {
		connection, err := listener.Accept()
		if err != nil {
			return
		}
		go func() {
			defer connection.Close()
			connection.SetDeadline(time.Now().Add(patience))
			if values, err := read(connection, received); err == nil {
				received <- values
				code, message := codes[code.Load()], "password refused"
				if code != codes[0] {
					message = strings.ReplaceAll(fmt.Sprint("wrong: ", values), "\x00", "")
				}
				text := "SFATAL\x00VFATAL\x00C" + code + "\x00M" + message + "\x00\x00"
				connection.Write(append(binary.BigEndian.AppendUint32([]byte{'E'}, uint32(len(text)+4)), text...))
			}
		}()
	}
}

func read(connection net.Conn, received chan<- map[string]string) (map[string]string, error) {
	const encryption = 80877103
	reader := bufio.NewReader(connection)
	body, err := packet(reader)
	if err == nil && len(body) >= 4 && binary.BigEndian.Uint32(body) == encryption {
		received <- onlyTLS
		if _, err := connection.Write([]byte("N")); err != nil {
			return nil, err
		}
		body, err = packet(reader)
	}
	if err != nil || len(body) < 4 {
		return nil, errors.New("no start")
	}
	sent := map[string]string{}
	fields := strings.Split(string(body[4:]), "\x00")
	// An empty name ends the list.
	for i := 0; i+1 < len(fields) && fields[i] != ""; i += 2 {
		sent[fields[i]] = fields[i+1]
	}
	if _, err := connection.Write([]byte{'R', 0, 0, 0, 8, 0, 0, 0, 3}); err != nil {
		return nil, err
	}
	if _, err := reader.ReadByte(); err != nil {
		return nil, err
	}
	password, err := packet(reader)
	if err != nil {
		return nil, err
	}
	values := effective(sent)
	values["the password"] = string(password)
	return values, nil
}

func packet(reader io.Reader) ([]byte, error) {
	var size [4]byte
	if _, err := io.ReadFull(reader, size[:]); err != nil {
		return nil, err
	}
	length := binary.BigEndian.Uint32(size[:])
	if length < 4 || length > 1<<20 {
		return nil, errors.New("no PostgreSQL")
	}
	body := make([]byte, length-4)
	_, err := io.ReadFull(reader, body)
	return body, err
}

// effective is what PostgreSQL makes of the values: it splits the options like a
// command line, and the values with a name of their own win over them.
func effective(sent map[string]string) map[string]string {
	values := map[string]string{}
	words := commandLine(sent["options"])
	for i := 0; i < len(words); i++ {
		setting := strings.TrimPrefix(words[i], "-c")
		if setting == "" && i+1 < len(words) {
			i++
			setting = words[i]
		}
		name, value, _ := strings.Cut(strings.TrimPrefix(setting, "--"), "=")
		values[strings.ToLower(strings.ReplaceAll(name, "-", "_"))] = value
	}
	for name, value := range sent {
		if name != "options" {
			values[strings.ToLower(name)] = value
		}
	}
	if values["database"] == "" {
		values["database"] = values["user"]
	}
	if values["application_name"] == "" {
		delete(values, "application_name")
	}
	return values
}

func commandLine(options string) []string {
	var words []string
	word, open, escaped := "", false, false
	for _, letter := range []byte(options) {
		switch {
		case escaped:
			word, escaped = word+string([]byte{letter}), false
		case letter == '\\':
			open, escaped = true, true
		case strings.IndexByte(" \t\n\v\f\r", letter) >= 0:
			if open {
				words = append(words, word)
			}
			word, open = "", false
		default:
			word, open = word+string([]byte{letter}), true
		}
	}
	if open {
		words = append(words, word)
	}
	return words
}

// madeUp builds an address, and breaks every second one. It has no digits, so that a
// broken one cannot name another port.
func madeUp(random *rand.Rand) address {
	pick := func(words ...string) string { return words[random.IntN(len(words))] }
	value := func() string {
		text := ""
		for range random.IntN(5) {
			text += pick("a", "Z", " ", "'", `\`, `"`, "%", "+", "=", "&", "/", ":", "@", "#", "?", "ü", "漢", "\t", "$", ",", ";")
		}
		return text
	}
	names := []string{"dbname", "database", "application_name", "fallback_application_name", "search_path", "my.setting", "options"}
	var text string
	if random.IntN(2) == 0 {
		quote := func(text string) string {
			escaped := strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(text)
			if text != "" && !strings.ContainsAny(text, " \t") && random.IntN(2) == 0 {
				return escaped
			}
			return "'" + escaped + "'"
		}
		parts := []string{"user=" + quote("ada"+value()), "password=" + quote(secret+value())}
		for range random.IntN(4) {
			parts = append(parts, pick(names...)+pick("=", " = ", "= ")+quote("v"+value()))
		}
		random.Shuffle(len(parts), func(i, j int) { parts[i], parts[j] = parts[j], parts[i] })
		text = strings.Join(parts, pick(" ", "  ", "\n"))
	} else {
		escape := func(text string) string {
			var out strings.Builder
			for _, letter := range []byte(text) {
				if letter >= 'a' && letter <= 'z' || letter >= 'A' && letter <= 'Z' {
					out.WriteByte(letter)
				} else {
					fmt.Fprintf(&out, "%%%02X", letter)
				}
			}
			return out.String()
		}
		text = pick("postgres", "postgresql") + "://" + escape("ada"+value()) + ":" + escape(secret+value()) + "@localhost/" + escape(value())
		for i := range random.IntN(4) {
			text += pick("&", "?")[:1]
			if i == 0 {
				text = text[:len(text)-1] + "?"
			}
			text += pick(names...) + "=" + escape("v"+value())
		}
	}
	if random.IntN(2) == 0 {
		letters := []rune(text)
		for range 1 + random.IntN(3) {
			at := random.IntN(len(letters))
			switch random.IntN(3) {
			case 0:
				letters = append(letters[:at], letters[at+1:]...)
			case 1:
				letters[at] = []rune(pick("'", `\`, "=", " ", "%", "&", "?", "#", "[", "]", "ü", "\x7f"))[0]
			default:
				letters = append(letters[:at], append([]rune(pick("'", `\`, "=", " ", "%", "&", ";", "@", "ü")), letters[at:]...)...)
			}
		}
		text = string(letters)
	}
	return address{text: text}
}

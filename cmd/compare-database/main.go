// Command compare-database migrates databases with miniflux_blood and with Miniflux
// and reports every difference.
//
// It starts from an empty database and from every older version, with data that the
// later migrations change or refuse. It also lets each program open the database of
// the other one, stops migrations in the middle, starts two at once, and compares
// what both programs make of the address of the database.
//
// DATABASE_URL names a PostgreSQL server as a URL, with a user who may create
// databases. The programs psql and pg_dump have to be there, in a version that is
// not older than the server.
//
// A program that takes too long or uses more than programs.MaxMemory is stopped, which
// fails the command, and no program runs on when the command ends, also if it is killed.
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/AhmetSIRIM/miniflux-blood/cmd/internal/programs"
)

// patience is longer than any migration or query of this command takes.
const patience = 2 * time.Minute

// started is before every migration of this run.
var started = time.Now()

func main() {
	log.SetFlags(0)
	if err := programs.Watch("compare-database"); err != nil {
		log.Fatal("compare-database: ", err)
	}
	ours := flag.String("ours", "", "the miniflux_blood program")
	theirs := flag.String("theirs", "", "the program built from testdata/miniflux")
	prefix := flag.String("prefix", "compare_database_", "how the names of the databases start; old ones with this start are dropped")
	rounds := flag.Int("rounds", 10, "how often to stop a migration at a random moment, and to start two at once")
	addresses := flag.Int("addresses", 200, "how many addresses to make up")
	seed := flag.Uint64("seed", 1, "decides the addresses and the moments")
	listen := flag.String("listen", "127.0.0.1:18020", "where the server that only reads addresses listens")
	flag.Parse()
	if *ours == "" || *theirs == "" {
		log.Fatal("compare-database: -ours and -theirs are needed")
	}
	if !regexp.MustCompile(`^[a-z_]+$`).MatchString(*prefix) {
		log.Fatal("compare-database: -prefix may only have small letters and underscores")
	}
	address, err := url.Parse(os.Getenv("DATABASE_URL"))
	if err != nil || address.Host == "" || address.User == nil {
		log.Fatal("compare-database: DATABASE_URL has to be a URL with a user and a host")
	}
	c := &comparison{ours: *ours, theirs: *theirs, prefix: *prefix, address: address}
	if err := c.run(*rounds, *addresses, *seed, *listen); err != nil {
		log.Fatal("compare-database: ", err)
	}
}

type comparison struct {
	ours, theirs, prefix string
	address              *url.URL
	latest               int
	differences          int
	lock                 sync.Mutex
}

func (c *comparison) run(rounds, addresses int, seed uint64, listen string) error {
	fmt.Printf("seed %d, %d rounds, %d made up addresses\n", seed, rounds, addresses)
	if err := c.dropAll(); err != nil {
		return err
	}
	if err := c.compareAddresses(addresses, seed, listen); err != nil {
		return err
	}
	if err := c.compareWaiting(listen); err != nil {
		return err
	}
	if err := c.findLatest(); err != nil {
		return err
	}
	if err := c.compareSessions(); err != nil {
		return err
	}
	for _, step := range []func() error{
		c.compareVersions,
		c.compareRefusals,
		c.compareCuts,
		func() error { return c.compareRandomCuts(rounds, seed) },
		func() error { return c.comparePairs(rounds, 0) },
		func() error { return c.comparePairs(rounds, 41) },
	} {
		if err := step(); err != nil {
			return err
		}
	}
	if err := c.dropAll(); err != nil {
		return err
	}
	if c.differences > 0 {
		return fmt.Errorf("%d differences", c.differences)
	}
	return nil
}

func (c *comparison) report(format string, values ...any) {
	c.lock.Lock()
	defer c.lock.Unlock()
	c.differences++
	fmt.Println(c.hide(fmt.Sprintf(format, values...)))
}

// hide keeps the password out of everything that this command prints.
func (c *comparison) hide(text string) string {
	if password, _ := c.address.User.Password(); password != "" {
		_, escaped, _ := strings.Cut(url.UserPassword("", password).String(), ":")
		text = strings.NewReplacer(password, "<password>", escaped, "<password>").Replace(text)
	}
	return text
}

func (c *comparison) findLatest() error {
	if err := c.create("first", ""); err != nil {
		return err
	}
	defer c.drop("first")
	got, err := c.migrate(c.theirs, "first")
	if err != nil {
		return err
	}
	found := regexp.MustCompile(`latest_version=(\d+)`).FindStringSubmatch(got.messages)
	if got.code != 0 || found == nil {
		return fmt.Errorf("Miniflux does not migrate an empty database: %s", c.hide(got.messages))
	}
	c.latest, err = strconv.Atoi(found[1])
	return err
}

// compareVersions starts from every version. The database grows with Miniflux, and each
// program migrates a copy of it.
func (c *comparison) compareVersions() error {
	if err := c.create("grown", ""); err != nil {
		return err
	}
	defer c.drop("grown")
	var group sync.WaitGroup
	var failures []error
	slots := make(chan struct{}, max(1, runtime.NumCPU()/2))
	for version := 0; version <= c.latest; version++ {
		if err := c.grow("grown", version); err != nil {
			return err
		}
		ours, theirs := fmt.Sprintf("ours_%d", version), fmt.Sprintf("theirs_%d", version)
		if err := errors.Join(c.create(ours, "grown"), c.create(theirs, "grown")); err != nil {
			return err
		}
		slots <- struct{}{}
		group.Go(func() {
			defer func() { <-slots }()
			if err := c.compareFrom(version, ours, theirs); err != nil {
				c.lock.Lock()
				failures = append(failures, fmt.Errorf("version %d: %w", version, err))
				c.lock.Unlock()
			}
		})
	}
	group.Wait()
	fmt.Printf("%d versions to start from, %d differences so far\n", c.latest+1, c.differences)
	return errors.Join(failures...)
}

func (c *comparison) compareFrom(version int, ours, theirs string) error {
	defer c.drop(ours)
	defer c.drop(theirs)
	start := fmt.Sprintf("from version %d", version)
	if err := c.compareRuns(start, ours, theirs, 0); err != nil {
		return err
	}
	// Each program opens what the other one made, and has nothing to do there. The last
	// step of Miniflux checks the version of the database, and goes on to use it.
	for _, step := range []struct{ program, name string }{{c.ours, ours}, {c.ours, theirs}, {c.theirs, ours}} {
		before, err := c.dump(step.name)
		if err != nil {
			return err
		}
		got, err := c.migrate(step.program, step.name)
		if err != nil {
			return err
		}
		after, err := c.dump(step.name)
		if err != nil {
			return err
		}
		if got.code != 0 || before != after {
			c.report("%s: %s does not leave %s as it is: exit code %d, %s", start, step.program, step.name, got.code, firstDifference(before, after))
		}
	}
	got, err := c.start(c.theirs, c.addressOf(ours), "-run-cleanup-tasks")
	if err != nil {
		return err
	}
	if got.code != 0 {
		c.report("%s: Miniflux refuses the database of ours: %s", start, got.messages)
	}
	return nil
}

const anyCode = -1

// compareRuns lets each program migrate its copy. Both have to end with the same code,
// the same messages and the same database. The code can be anyCode.
func (c *comparison) compareRuns(start, ours, theirs string, code int) error {
	expected, err := c.migrated(c.theirs, theirs)
	if err != nil {
		return err
	}
	actual, err := c.migrated(c.ours, ours)
	if err != nil {
		return err
	}
	if code != anyCode && expected.code != code {
		return fmt.Errorf("%s: Miniflux ends with %d and not with %d: %s", start, expected.code, code, c.hide(expected.messages))
	}
	if expected.code != actual.code || expected.messages != actual.messages {
		c.report("%s: Miniflux ends with %d: %s\n  ours with %d: %s", start, expected.code, expected.messages, actual.code, actual.messages)
	}
	if expected.content != actual.content {
		c.report("%s: %s", start, firstDifference(expected.content, actual.content))
	}
	return nil
}

// compareRefusals starts from databases that Miniflux cannot migrate to the end.
func (c *comparison) compareRefusals() error {
	for _, refusal := range refusals {
		if err := errors.Join(c.create("theirs", ""), c.grow("theirs", refusal.version), c.query("theirs", refusal.change)); err != nil {
			return err
		}
		if err := c.create("ours", "theirs"); err != nil {
			return err
		}
		if err := c.compareRuns(refusal.name, "ours", "theirs", refusal.code); err != nil {
			return err
		}
		if err := errors.Join(c.drop("ours"), c.drop("theirs")); err != nil {
			return err
		}
	}
	fmt.Printf("%d databases that stop a migration, %d differences so far\n", len(refusals), c.differences)
	return nil
}

// grow brings a database to a version with Miniflux, and adds the data of each version
// on the way.
func (c *comparison) grow(name string, version int) error {
	current := 0
	if text, err := c.ask(name, `SELECT version FROM schema_version`); err == nil {
		if current, err = strconv.Atoi(text); err != nil {
			return err
		}
	}
	for current < version {
		next := version
		for _, sample := range samples {
			if sample.version > current && sample.version < next {
				next = sample.version
			}
		}
		got, err := c.start(c.theirs, c.addressOf(name), "migrate-to", strconv.Itoa(next))
		if err != nil {
			return err
		}
		if got.code != 0 {
			return fmt.Errorf("Miniflux does not reach version %d: %s", next, c.hide(got.messages))
		}
		for _, sample := range samples {
			if sample.version == next {
				if err := c.query(name, sample.change); err != nil {
					return fmt.Errorf("data for version %d: %w", next, err)
				}
			}
		}
		current = next
	}
	return nil
}

type outcome struct {
	code     int
	messages string
	content  string
}

// migrated runs a migration and adds what the database has in the end.
func (c *comparison) migrated(program, name string) (outcome, error) {
	start := time.Now()
	got, err := c.migrate(program, name)
	if err != nil {
		return got, err
	}
	end := time.Now()
	content, err := c.dump(name)
	if err != nil {
		return got, err
	}
	got.content, err = comparable(content, start, end)
	return got, err
}

func (c *comparison) migrate(program, name string) (outcome, error) {
	return c.start(program, c.addressOf(name), "-migrate")
}

func (c *comparison) start(program, address string, arguments ...string) (outcome, error) {
	got, err := run(program, append(os.Environ(), "DATABASE_URL="+address), arguments...)
	if c.hide(got.messages) != got.messages {
		return got, fmt.Errorf("%s shows the password", program)
	}
	return got, err
}

// run waits for a program. Only a program that does not end by itself is a failure.
func run(program string, environment []string, arguments ...string) (outcome, error) {
	command := exec.Command(program, arguments...)
	command.Env = environment
	var messages bytes.Buffer
	command.Stdout, command.Stderr = &messages, &messages
	err := programs.Run(command, patience, func() string { return program })
	if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.Exited() {
		err = nil
	}
	if err != nil {
		return outcome{}, fmt.Errorf("%s: %w", program, err)
	}
	return outcome{code: command.ProcessState.ExitCode(), messages: strings.TrimSpace(messages.String())}, nil
}

func (c *comparison) addressOf(name string) string {
	address := *c.address
	address.Path = "/" + c.prefix + name
	return address.String()
}

// tool prepares psql or pg_dump, which take the password from the environment.
func (c *comparison) tool(program string, arguments ...string) *exec.Cmd {
	command := exec.Command(program, arguments...)
	password, _ := c.address.User.Password()
	host, port, err := net.SplitHostPort(c.address.Host)
	if err != nil {
		host, port = c.address.Host, "5432"
	}
	command.Env = append(os.Environ(), "PGHOST="+host, "PGPORT="+port, "PGUSER="+c.address.User.Username(), "PGPASSWORD="+password, "PGTZ=UTC")
	return command
}

func (c *comparison) output(program string, arguments ...string) (string, error) {
	command := c.tool(program, arguments...)
	var output, messages bytes.Buffer
	command.Stdout, command.Stderr = &output, &messages
	if err := programs.Run(command, patience, func() string { return program }); err != nil {
		return "", fmt.Errorf("%s: %w: %s", program, err, c.hide(messages.String()))
	}
	return output.String(), nil
}

// ask runs queries in one of the databases and returns the values of the answer.
func (c *comparison) ask(name, queries string) (string, error) {
	output, err := c.output("psql", "-X", "-q", "-A", "-t", "-v", "ON_ERROR_STOP=1", "-d", c.prefix+name, "-c", queries)
	return strings.TrimSpace(output), err
}

func (c *comparison) query(name, queries string) error {
	_, err := c.ask(name, queries)
	return err
}

func (c *comparison) dump(name string) (string, error) {
	output, err := c.output("pg_dump", "--no-owner", "-d", c.prefix+name)
	// New versions of pg_dump put a random word behind these.
	return regexp.MustCompile(`(?m)^\\(un)?restrict .*$`).ReplaceAllString(output, ""), err
}

// manage runs a query outside of the databases that this command makes.
func (c *comparison) manage(query string) (string, error) {
	return c.output("psql", "-X", "-q", "-A", "-t", "-v", "ON_ERROR_STOP=1", "-d", "postgres", "-c", query)
}

func (c *comparison) create(name, template string) error {
	query := "CREATE DATABASE " + c.prefix + name
	if template != "" {
		query += " TEMPLATE " + c.prefix + template
	}
	_, err := c.manage(query)
	return err
}

func (c *comparison) drop(name string) error {
	_, err := c.manage("DROP DATABASE IF EXISTS " + c.prefix + name + " WITH (FORCE)")
	return err
}

func (c *comparison) dropAll() error {
	names, err := c.manage("SELECT datname FROM pg_database")
	if err != nil {
		return err
	}
	for name := range strings.Lines(names) {
		if name, ours := strings.CutPrefix(strings.TrimSpace(name), c.prefix); ours {
			err = errors.Join(err, c.drop(name))
		}
	}
	return err
}

// comparable brings a dump into a form that is the same for two runs of the same
// migrations: the order of the rows, the moments of the run and the random names are
// not.
func comparable(dump string, start, end time.Time) (string, error) {
	var out []string
	var rows []string
	var columns []string
	table := ""
	names := map[string]bool{}
	header := regexp.MustCompile(`^COPY (\S+) \((.*)\) FROM stdin;$`)
	random := regexp.MustCompile(`^[0-9a-f]{40}$`)
	for line := range strings.SplitSeq(dump, "\n") {
		if table == "" {
			out = append(out, line)
			if found := header.FindStringSubmatch(line); found != nil {
				table, columns = found[1], strings.Split(found[2], ", ")
			}
			continue
		}
		if line == `\.` {
			slices.Sort(rows)
			out = append(append(out, rows...), line)
			rows, table = nil, ""
			continue
		}
		values := strings.Split(line, "\t")
		if len(values) != len(columns) {
			return "", fmt.Errorf("the dump of %s has a row with %d values for %d columns", table, len(values), len(columns))
		}
		for i, value := range values {
			if table == "public.icons" && columns[i] == "external_id" && random.MatchString(value) {
				if names[value] {
					return "", errors.New("two icons have the same random name")
				}
				names[value] = true
				values[i] = "<random>"
			}
			date, err := time.Parse("2006-01-02 15:04:05.999999-07", value)
			if err == nil && !date.Before(start.Truncate(time.Microsecond)) && !date.After(end) {
				values[i] = "<now>"
			}
		}
		rows = append(rows, strings.Join(values, "\t"))
	}
	return strings.Join(out, "\n"), nil
}

func firstDifference(expected, actual string) string {
	left, right := strings.Split(expected, "\n"), strings.Split(actual, "\n")
	for i := range max(len(left), len(right)) {
		one, other := "<end>", "<end>"
		if i < len(left) {
			one = left[i]
		}
		if i < len(right) {
			other = right[i]
		}
		if one != other {
			return fmt.Sprintf("line %d of the dump is %.300q, and then %.300q", i+1, one, other)
		}
	}
	return "the dumps are the same"
}

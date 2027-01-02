package main

import (
	"bufio"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/AhmetSIRIM/miniflux-blood/cmd/internal/programs"
)

// cut is a moment in the middle of a migration. The lock makes the migration wait there.
type cut struct {
	name    string
	version int
	lock    string
}

var cuts = []cut{
	{"before the change", 5, "LOCK TABLE users IN ACCESS SHARE MODE; LOCK TABLE integrations IN SHARE MODE"},
	{"between the change and the version", 1, "LOCK TABLE schema_version IN SHARE MODE"},
	{"while it moves the column extra", 42, "LOCK TABLE users IN SHARE MODE"},
	{"while it names the icons", 106, "LOCK TABLE icons IN SHARE MODE"},
	{"while it renames the time zones", 116, "LOCK TABLE users IN SHARE MODE"},
	{"before the last version", 137, "LOCK TABLE schema_version IN SHARE MODE"},
}

// compareCuts stops both programs at the same moments, once by ending the program and
// once by ending its connection. The database has to be the same afterwards, and a
// second run has to finish the work.
func (c *comparison) compareCuts() error {
	for _, cut := range cuts {
		if err := errors.Join(c.create("cut", ""), c.grow("cut", cut.version)); err != nil {
			return err
		}
		for _, way := range []string{"program", "connection"} {
			var results [2]outcome
			for i, program := range []string{c.theirs, c.ours} {
				name := []string{"theirs", "ours"}[i]
				if err := c.create(name, "cut"); err != nil {
					return err
				}
				var err error
				if results[i], err = c.stop(program, name, cut.lock, way); err != nil {
					return fmt.Errorf("%s: %w", cut.name, err)
				}
			}
			start := fmt.Sprintf("%s, without its %s", cut.name, way)
			if results[0] != results[1] {
				c.report("%s: Miniflux ends with %d: %s\n  ours with %d: %s\n  %s", start, results[0].code, results[0].messages,
					results[1].code, results[1].messages, firstDifference(results[0].content, results[1].content))
			}
			if err := c.compareRuns(start+", a second time", "ours", "theirs", 0); err != nil {
				return err
			}
			if err := errors.Join(c.drop("ours"), c.drop("theirs")); err != nil {
				return err
			}
		}
		if err := c.drop("cut"); err != nil {
			return err
		}
	}
	fmt.Printf("%d moments to stop a migration, in 2 ways each, %d differences so far\n", len(cuts), c.differences)
	return nil
}

// stop starts a migration, waits until the lock holds it, and ends it.
func (c *comparison) stop(program, name, lock, way string) (outcome, error) {
	holder := c.tool("psql", "-X", "-q", "-A", "-t", "-v", "ON_ERROR_STOP=1", "-d", c.prefix+name)
	input, err := holder.StdinPipe()
	if err != nil {
		return outcome{}, err
	}
	output, err := holder.StdoutPipe()
	if err != nil {
		return outcome{}, err
	}
	// The lock has to be there until the migration is over, which can take its time after another wait.
	holding, err := programs.Start(holder, 3*patience, func() string { return "psql, which locks " + name })
	if err != nil {
		return outcome{}, err
	}
	defer func() {
		input.Close()
		holding.Kill()
		holding.Wait()
	}()
	fmt.Fprintf(input, "SET lock_timeout = %d; BEGIN; %s; SELECT 'locked';\n", patience.Milliseconds(), lock)
	if line, err := bufio.NewReader(output).ReadString('\n'); err != nil || strings.TrimSpace(line) != "locked" {
		return outcome{}, fmt.Errorf("the lock is refused: %q, %w", line, err)
	}

	migration := exec.Command(program, "-migrate")
	migration.Env = append(os.Environ(), "DATABASE_URL="+c.addressOf(name))
	var messages strings.Builder
	migration.Stdout, migration.Stderr = &messages, &messages
	migrating, err := programs.Start(migration, patience, func() string { return program })
	if err != nil {
		return outcome{}, err
	}
	waiting := "FROM pg_stat_activity WHERE datname = '" + c.prefix + name + "' AND wait_event_type = 'Lock'"
	if err := c.waitFor("SELECT count(*) "+waiting, "1"); err != nil {
		migrating.Kill()
		migrating.Wait()
		return outcome{}, err
	}
	if way == "program" {
		migrating.Kill()
	} else {
		if _, err := c.manage("SELECT pg_terminate_backend(pid) " + waiting); err != nil {
			migrating.Kill()
			migrating.Wait()
			return outcome{}, err
		}
	}
	if err := ending(migrating.Wait()); err != nil {
		return outcome{}, err
	}
	fmt.Fprintln(input, "ROLLBACK;")
	input.Close()
	// The server only sees that a program is gone when it writes to it.
	if err := c.waitFor("SELECT count(*) FROM pg_stat_activity WHERE datname = '"+c.prefix+name+"'", "0"); err != nil {
		return outcome{}, err
	}
	content, err := c.dump(name)
	if err != nil {
		return outcome{}, err
	}
	if content, err = comparable(content, time.Now(), time.Now()); err != nil {
		return outcome{}, err
	}
	return outcome{code: migration.ProcessState.ExitCode(), messages: strings.TrimSpace(messages.String()), content: content}, nil
}

// ending returns the result of a program that this command stops on purpose. That it fails is right, but not that it had to
// be stopped for its time or its memory.
func ending(result error) error {
	if _, isExit := errors.AsType[*exec.ExitError](result); isExit {
		return nil
	}
	return result
}

func (c *comparison) waitFor(query, answer string) error {
	for start := time.Now(); time.Since(start) < patience; time.Sleep(10 * time.Millisecond) {
		got, err := c.manage(query)
		if err != nil {
			return err
		}
		if strings.TrimSpace(got) == answer {
			return nil
		}
	}
	return fmt.Errorf("still not %s: %s", answer, query)
}

// compareRandomCuts ends the programs at any moment. What they leave has to be exactly
// one of the versions of Miniflux.
func (c *comparison) compareRandomCuts(rounds int, seed uint64) error {
	random := rand.New(rand.NewPCG(seed, 1))
	if err := c.create("whole", ""); err != nil {
		return err
	}
	start := time.Now()
	if got, err := c.migrate(c.ours, "whole"); err != nil || got.code != 0 {
		return fmt.Errorf("the migration fails: %s, %w", c.hide(got.messages), err)
	}
	whole := time.Since(start)
	final, err := c.dump("whole")
	if err != nil {
		return err
	}
	versions := map[string]bool{}
	for range rounds {
		for _, program := range []string{c.theirs, c.ours} {
			if err := errors.Join(c.create("cut", ""), c.create("clean", "")); err != nil {
				return err
			}
			command := exec.Command(program, "-migrate")
			command.Env = append(os.Environ(), "DATABASE_URL="+c.addressOf("cut"))
			migrating, err := programs.Start(command, patience, func() string { return program })
			if err != nil {
				return err
			}
			time.Sleep(random.N(whole))
			migrating.Kill()
			if err := ending(migrating.Wait()); err != nil {
				return err
			}
			if err := c.waitFor("SELECT count(*) FROM pg_stat_activity WHERE datname = '"+c.prefix+"cut'", "0"); err != nil {
				return err
			}
			left, err := c.dump("cut")
			if err != nil {
				return err
			}
			version, err := c.ask("cut", "SELECT to_regclass('schema_version')")
			if err == nil && version != "" {
				version, err = c.ask("cut", "SELECT version FROM schema_version")
			}
			if err != nil {
				return err
			}
			versions[version] = true
			if version != "" {
				if got, err := c.start(c.theirs, c.addressOf("clean"), "migrate-to", version); err != nil || got.code != 0 {
					return fmt.Errorf("no clean version %s: %s, %w", version, c.hide(got.messages), err)
				}
			}
			clean, err := c.dump("clean")
			if err != nil {
				return err
			}
			if left != clean {
				c.report("%s stopped in version %q: %s", program, version, firstDifference(clean, left))
			}
			if got, err := c.migrate(program, "cut"); err != nil || got.code != 0 {
				c.report("%s does not finish after a stop in version %q: %s %v", program, version, got.messages, err)
			}
			if left, err = c.dump("cut"); err != nil {
				return err
			}
			if left != final {
				c.report("%s after a stop in version %q: %s", program, version, firstDifference(final, left))
			}
			if err := errors.Join(c.drop("cut"), c.drop("clean")); err != nil {
				return err
			}
		}
	}
	fmt.Printf("%d random stops in %d different versions, %d differences so far\n", 2*rounds, len(versions), c.differences)
	return c.drop("whole")
}

// comparePairs starts two migrations of a database at once. Nothing keeps them apart in
// Miniflux, so chance decides which one stops. This checks that one always reaches the
// end, that the other one stops with a mistake of the database if it stops, and that
// the database is whole. The slower one can also repeat a version that bears it, and
// writes this older version down. That counts as whole only if Miniflux makes the same
// of a whole database when it repeats the version.
func (c *comparison) comparePairs(rounds, version int) error {
	if err := errors.Join(c.create("start", ""), c.grow("start", version), c.create("whole", "start")); err != nil {
		return err
	}
	if got, err := c.migrate(c.theirs, "whole"); err != nil || got.code != 0 {
		return fmt.Errorf("the migration fails: %s, %w", c.hide(got.messages), err)
	}
	final, err := c.pairContent("whole")
	if err != nil {
		return err
	}
	expected := regexp.MustCompile(`^code 0 $|^code 1 \[Migration v\d+\] pq: `)
	pairs := []struct {
		name     string
		programs [2]string
	}{
		{"Miniflux and Miniflux", [2]string{c.theirs, c.theirs}},
		{"ours and ours", [2]string{c.ours, c.ours}},
		{"Miniflux and ours", [2]string{c.theirs, c.ours}},
	}
	for _, pair := range pairs {
		endings, repeated := map[string]int{}, 0
		for range rounds {
			if err := c.create("pair", "start"); err != nil {
				return err
			}
			var results [2]outcome
			var failures [2]error
			var group sync.WaitGroup
			for i, program := range pair.programs {
				group.Go(func() { results[i], failures[i] = c.migrate(program, "pair") })
			}
			group.Wait()
			if err := errors.Join(failures[0], failures[1]); err != nil {
				return err
			}
			for _, result := range results {
				_, message, _ := strings.Cut(result.messages, "\n")
				ending := fmt.Sprintf("code %d %s", result.code, message)
				endings[ending]++
				if !expected.MatchString(ending) {
					c.report("%s at once from version %d: %s", pair.name, version, ending)
				}
			}
			if results[0].code != 0 && results[1].code != 0 {
				c.report("%s at once from version %d: none reaches the end", pair.name, version)
			}
			left, err := c.pairContent("pair")
			if err != nil {
				return err
			}
			if left != final {
				isRepeated, err := c.isRepeated("pair", left)
				if err != nil {
					return err
				}
				if isRepeated {
					repeated++
					// Whether such a database can be finished depends on the version.
					err = errors.Join(c.create("ours", "pair"), c.create("theirs", "pair"), c.compareRuns(pair.name+", then once more", "ours", "theirs", anyCode),
						c.drop("ours"), c.drop("theirs"), c.drop("pair"))
					if err != nil {
						return err
					}
					continue
				}
				c.report("%s at once from version %d: %s", pair.name, version, firstDifference(final, left))
			}
			if got, err := c.migrate(c.ours, "pair"); err != nil || got.code != 0 {
				c.report("%s at once from version %d, then ours: %s %v", pair.name, version, got.messages, err)
			}
			if left, err = c.pairContent("pair"); err != nil {
				return err
			}
			if left != final {
				c.report("%s at once from version %d, then ours: %s", pair.name, version, firstDifference(final, left))
			}
			if err := c.drop("pair"); err != nil {
				return err
			}
		}
		fmt.Printf("%s at once from version %d, %d times, %d differences so far:\n", pair.name, version, rounds, c.differences)
		if repeated > 0 {
			fmt.Printf("  %d x a version was repeated\n", repeated)
		}
		for ending, count := range endings {
			fmt.Printf("  %d x %s\n", count, c.hide(ending))
		}
	}
	return errors.Join(c.drop("whole"), c.drop("start"))
}

// isRepeated tells whether Miniflux brings a whole database to the same content, by
// repeating the version that the named database has, and maybe some before it.
func (c *comparison) isRepeated(name, content string) (bool, error) {
	text, err := c.ask(name, "SELECT version FROM schema_version")
	if err != nil {
		return false, err
	}
	version, err := strconv.Atoi(text)
	if err != nil || version >= c.latest {
		return false, nil
	}
	for start := version - 1; start >= 0; start-- {
		if err := errors.Join(c.create("repeated", "whole"), c.query("repeated", fmt.Sprintf("UPDATE schema_version SET version = '%d'", start))); err != nil {
			return false, err
		}
		got, err := c.start(c.theirs, c.addressOf("repeated"), "migrate-to", text)
		if err != nil {
			return false, err
		}
		made, err := c.pairContent("repeated")
		if err := errors.Join(err, c.drop("repeated")); err != nil {
			return false, err
		}
		if got.code != 0 || made == content {
			return got.code == 0, nil
		}
	}
	return false, nil
}

// pairContent is a dump without the moments of the migrations.
func (c *comparison) pairContent(name string) (string, error) {
	content, err := c.dump(name)
	if err != nil {
		return "", err
	}
	return comparable(content, started, time.Now())
}

package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	// maxMemory is how many bytes of memory a program may use. A mistake in one could otherwise stop the whole computer.
	// It is only looked at now and then, so a program can use more for a moment.
	maxMemory = 2 << 30
	// maxOutput is how many bytes of what a program writes this command keeps in its own memory.
	maxOutput = 256 << 20
	// guardArgument makes this command the guard of another one.
	guardArgument = "guard-programs"
	// parentVariable tells the program of src/comparison whom to watch.
	parentVariable = "COMPARISON_PARENT"
)

// programs are those that run now. Each one is in a process group of its own, which ends as a whole.
var programs = struct {
	sync.Mutex
	running map[int]*program
	guard   io.Writer
}{running: map[int]*program{}}

type program struct {
	*exec.Cmd
	// place says what the program works on.
	place func() string
	// stopped is why this command has ended the program.
	stopped error
}

// watchPrograms keeps programs from running on when they use too much memory, or when this command or the one that started
// it ends, however that happens.
func watchPrograms() error {
	reader, writer, err := os.Pipe()
	if err != nil {
		return err
	}
	path, err := os.Executable()
	if err != nil {
		return err
	}
	guard := exec.Command(path, guardArgument)
	guard.Stdin, guard.Stderr = reader, os.Stderr
	guard.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	parents, err := parentsNow()
	if err != nil {
		return err
	}
	if err := guard.Start(); err != nil {
		return err
	}
	// Only without a reader here does writing fail when the guard is gone.
	reader.Close()
	programs.guard = writer
	go func() {
		err := guard.Wait()
		endAll(fmt.Errorf("the guard has ended: %v", err))
	}()
	go func() {
		for range time.Tick(50 * time.Millisecond) {
			if err := checkPrograms(parents); err != nil {
				endAll(err)
			}
		}
	}()
	return nil
}

// endAll ends the programs and this command.
func endAll(reason error) {
	programs.Lock()
	for id := range programs.running {
		syscall.Kill(-id, syscall.SIGKILL)
	}
	log.Fatal("compare: ", reason)
}

// parentsNow returns who started this command, and who started go run if it was that.
func parentsNow() ([]int, error) {
	parents := []int{os.Getppid()}
	rows, err := processes("ppid=,comm=", parents)
	if err != nil {
		return nil, err
	}
	if len(rows) == 1 && (rows[0][1] == "go" || strings.HasSuffix(rows[0][1], "/go")) {
		above, err := strconv.Atoi(rows[0][0])
		if err != nil {
			return nil, err
		}
		parents = append(parents, above)
	}
	return parents, nil
}

// processes returns these columns for each of the processes that is there. On a busy computer ps can fail, so it gets more
// than one try.
func processes(columns string, ids []int) (rows [][]string, err error) {
	for try := range 5 {
		time.Sleep(time.Duration(try) * 100 * time.Millisecond)
		if rows, err = processesOnce(columns, ids); err == nil {
			return rows, nil
		}
	}
	return nil, fmt.Errorf("ps: %w", err)
}

func processesOnce(columns string, ids []int) ([][]string, error) {
	var list []string
	for _, id := range ids {
		list = append(list, strconv.Itoa(id))
	}
	output, err := exec.Command("ps", "-o", columns, "-p", strings.Join(list, ",")).Output()
	// Without any of the processes, ps fails and says nothing.
	if exit, ok := errors.AsType[*exec.ExitError](err); ok && len(output) == 0 && len(exit.Stderr) == 0 {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var rows [][]string
	for line := range strings.Lines(string(output)) {
		rows = append(rows, strings.Fields(line))
	}
	return rows, nil
}

func checkPrograms(parents []int) error {
	gone := errors.New("whoever started this command has ended")
	if os.Getppid() != parents[0] {
		return gone
	}
	programs.Lock()
	ids := []int{parents[0]}
	for id := range programs.running {
		ids = append(ids, id)
	}
	programs.Unlock()
	rows, err := processes("pid=,ppid=,rss=", ids)
	if err != nil {
		return err
	}
	programs.Lock()
	defer programs.Unlock()
	for _, row := range rows {
		id, err := strconv.Atoi(row[0])
		above, otherErr := strconv.Atoi(row[1])
		kibibytes, lastErr := strconv.Atoi(row[2])
		if err := errors.Join(err, otherErr, lastErr); err != nil {
			return err
		}
		if id == parents[0] && len(parents) > 1 && above != parents[1] {
			return gone
		}
		if p := programs.running[id]; p != nil && p.stopped == nil && kibibytes<<10 > maxMemory {
			p.end(fmt.Errorf("stopped, because it used more than %d MiB of memory", maxMemory>>20))
		}
	}
	return nil
}

// end stops the program with everything that it has started. The programs have to be locked.
func (p *program) end(reason error) {
	p.stopped = reason
	syscall.Kill(-p.Process.Pid, syscall.SIGKILL)
}

func startProgram(command *exec.Cmd, place func() string) (*program, error) {
	if command.Env == nil {
		command.Env = os.Environ()
	}
	command.Env = append(command.Env, fmt.Sprintf("%s=%d", parentVariable, os.Getpid()))
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	p := &program{Cmd: command, place: place}
	programs.Lock()
	defer programs.Unlock()
	if err := command.Start(); err != nil {
		return nil, err
	}
	programs.running[command.Process.Pid] = p
	if _, err := fmt.Fprintf(programs.guard, "+%d\n", command.Process.Pid); err != nil {
		p.end(err)
	}
	return p, nil
}

// wait returns when the program has ended, and says what it was working on if this command had to end it.
func (p *program) wait() error {
	err := p.Wait()
	programs.Lock()
	defer programs.Unlock()
	delete(programs.running, p.Process.Pid)
	// What the program has started goes with it.
	syscall.Kill(-p.Process.Pid, syscall.SIGKILL)
	if _, err := fmt.Fprintf(programs.guard, "-%d\n", p.Process.Pid); err != nil {
		return err
	}
	if p.stopped != nil {
		return fmt.Errorf("%s: %w", p.place(), p.stopped)
	}
	return err
}

// kill ends the program without a reason that its result names.
func (p *program) kill() { syscall.Kill(-p.Process.Pid, syscall.SIGKILL) }

// runProgram waits for the end of a program, which has this much time.
func runProgram(command *exec.Cmd, limit time.Duration, place func() string) error {
	p, err := startProgram(command, place)
	if err != nil {
		return err
	}
	timer := time.AfterFunc(limit, func() {
		programs.Lock()
		defer programs.Unlock()
		if programs.running[p.Process.Pid] == p && p.stopped == nil {
			p.end(fmt.Errorf("stopped, because it was not finished after %s", limit))
		}
	})
	defer timer.Stop()
	return p.wait()
}

// guardPrograms reads which programs run from another command, and ends those that are left when it is gone.
func guardPrograms() {
	running := map[int]bool{}
	for lines := bufio.NewScanner(os.Stdin); lines.Scan(); {
		id, err := strconv.Atoi(lines.Text()[1:])
		if err != nil || id <= 1 {
			log.Fatalf("compare: no program for the guard: %q", lines.Text())
		}
		if lines.Text()[0] == '+' {
			running[id] = true
		} else {
			delete(running, id)
		}
	}
	for id := range running {
		syscall.Kill(-id, syscall.SIGKILL)
	}
}

// lineCounter keeps what a program writes, up to maxOutput, and how many lines that are.
type lineCounter struct {
	sync.Mutex
	text  bytes.Buffer
	lines int
	// isFull says that the program has written more. It gets a closed pipe then, and ends with an error of its own.
	isFull bool
}

func (c *lineCounter) Write(data []byte) (int, error) {
	c.Lock()
	defer c.Unlock()
	if c.text.Len()+len(data) > maxOutput {
		c.isFull = true
		return 0, fmt.Errorf("the program writes more than %d MiB", maxOutput>>20)
	}
	c.lines += bytes.Count(data, []byte("\n"))
	return c.text.Write(data)
}

func (c *lineCounter) count() int {
	c.Lock()
	defer c.Unlock()
	return c.lines
}

// Package programs starts programs for the commands that compare them. None of these programs uses too much memory, or
// runs on after the command or the one who started it has ended, however that happens.
package programs

import (
	"bufio"
	"context"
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
	"unsafe"
)

const (
	// MaxMemory is how many bytes of memory a program may use. A mistake in one could otherwise stop the whole computer.
	// It is only looked at now and then, so a program can use more for a moment.
	MaxMemory = 2 << 30
	// guardArgument makes a command the guard of another one.
	guardArgument = "guard-programs"
	// maxDelay is how long the output of a program can stay open after its end.
	maxDelay = 5 * time.Second
	// NoLimit is the limit of a program that somebody else ends, such as a server.
	NoLimit time.Duration = 0
	// parentVariable tells the program of src/comparison whom to watch.
	parentVariable = "COMPARISON_PARENT"
)

// Why this command has ended a program.
var (
	ErrTime   = errors.New("it was not finished in time")
	ErrMemory = errors.New("it used too much memory")
)

// name is that of the command, for its messages.
var name string

// all are those that run now. Each one is in a process group of its own, which ends as a whole.
var all = struct {
	sync.Mutex
	running map[int]*Program
	guard   io.Writer
}{running: map[int]*Program{}}

// Program is one that runs, or has run.
type Program struct {
	command *exec.Cmd
	// place says what the program works on.
	place func() string
	// stopped is why this command has ended the program.
	stopped error
	timer   *time.Timer
}

// Watch has to come first in a command with this name. It keeps the programs from using too much memory, and ends them with
// the command or the one that started it. If this process is the guard of a command, it does not return before that command
// has ended, and then ends itself.
func Watch(command string) error {
	name = command
	if len(os.Args) == 2 && os.Args[1] == guardArgument {
		guardPrograms()
		os.Exit(0)
	}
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
	all.guard = writer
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
	all.Lock()
	for id := range all.running {
		syscall.Kill(-id, syscall.SIGKILL)
	}
	log.Fatal(name, ": ", reason)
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
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, "ps", "-o", columns, "-p", strings.Join(list, ",")).Output()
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
	all.Lock()
	ids := []int{parents[0]}
	for id := range all.running {
		ids = append(ids, id)
	}
	all.Unlock()
	rows, err := processes("pid=,ppid=,rss=", ids)
	if err != nil {
		return err
	}
	all.Lock()
	defer all.Unlock()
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
		if p := all.running[id]; p != nil && p.stopped == nil && kibibytes<<10 > MaxMemory {
			p.end(fmt.Errorf("stopped, because %w, more than %d MiB", ErrMemory, MaxMemory>>20))
		}
	}
	return nil
}

// end stops the program with everything that it has started. The programs have to be locked.
func (p *Program) end(reason error) {
	p.stopped = reason
	p.signal()
}

// signal ends the processes of the program. The number of one that is over can belong to somebody else. The programs have to
// be locked.
func (p *Program) signal() {
	if all.running[p.command.Process.Pid] == p && p.command.Process.Signal(syscall.Signal(0)) == nil {
		syscall.Kill(-p.command.Process.Pid, syscall.SIGKILL)
	}
}

// Start starts a program, which has this much time. place says what the program works on, for the message if it has to be
// ended.
func Start(command *exec.Cmd, limit time.Duration, place func() string) (*Program, error) {
	if command.Env == nil {
		command.Env = os.Environ()
	}
	command.Env = append(command.Env, fmt.Sprintf("%s=%d", parentVariable, os.Getpid()))
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// A process that has left the group of the program can keep its output open.
	command.WaitDelay = maxDelay
	p := &Program{command: command, place: place}
	all.Lock()
	defer all.Unlock()
	if err := command.Start(); err != nil {
		return nil, err
	}
	all.running[command.Process.Pid] = p
	if _, err := fmt.Fprintf(all.guard, "+%d\n", command.Process.Pid); err != nil {
		p.end(err)
	}
	if limit != NoLimit {
		p.timer = time.AfterFunc(limit, func() {
			all.Lock()
			defer all.Unlock()
			if p.stopped == nil {
				p.end(fmt.Errorf("stopped, because %w, after %s", ErrTime, limit))
			}
		})
	}
	return p, nil
}

// Wait returns when the program has ended. If this command had to end it, the mistake has ErrTime or ErrMemory, and what the
// program was working on. A program that fails by itself or that Kill has ended gives an exec.ExitError.
func (p *Program) Wait() error {
	failure := waitForEnd(p.command.Process.Pid)
	if p.timer != nil {
		p.timer.Stop()
	}
	failure = errors.Join(failure, p.forget())
	err := p.command.Wait()
	if failure != nil {
		return failure
	}
	all.Lock()
	defer all.Unlock()
	if p.stopped != nil {
		return fmt.Errorf("%s: %w", p.place(), p.stopped)
	}
	return err
}

// forget ends what the program has started, and takes it out of those that run. It has ended, but its number belongs to it
// until somebody asks for its result.
func (p *Program) forget() error {
	all.Lock()
	defer all.Unlock()
	id := p.command.Process.Pid
	if all.running[id] != p {
		return nil
	}
	syscall.Kill(-id, syscall.SIGKILL)
	delete(all.running, id)
	_, err := fmt.Fprintf(all.guard, "-%d\n", id)
	return err
}

// waitForEnd returns when a process that this command has started has ended, and leaves its result for who asks for it.
func waitForEnd(id int) error {
	const (
		oneProcess = 1
		// The place of what has happened in the result, and its value for a process that only waits to go on.
		code    = 2
		stopped = 5
	)
	// The system writes the result here. It needs less than this on every one.
	var result [64]int32
	for {
		_, _, mistake := syscall.Syscall6(syscall.SYS_WAITID, oneProcess, uintptr(id), uintptr(unsafe.Pointer(&result)), syscall.WEXITED|syscall.WNOWAIT, 0, 0)
		if mistake == 0 && result[code] != stopped {
			return nil
		}
		if mistake == 0 {
			// macOS also returns for a stopped process, and would do so again at once.
			time.Sleep(50 * time.Millisecond)
			continue
		}
		if mistake != syscall.EINTR {
			return fmt.Errorf("waiting for a program: %w", mistake)
		}
	}
}

// Kill ends the program without a reason that its result names.
func (p *Program) Kill() {
	all.Lock()
	defer all.Unlock()
	p.signal()
}

// Run waits for the end of a program, which has this much time.
func Run(command *exec.Cmd, limit time.Duration, place func() string) error {
	p, err := Start(command, limit, place)
	if err != nil {
		return err
	}
	return p.Wait()
}

// guardPrograms reads which programs run from another command, and ends those that are left when it is gone.
func guardPrograms() {
	running := map[int]bool{}
	for lines := bufio.NewScanner(os.Stdin); lines.Scan(); {
		id, err := strconv.Atoi(lines.Text()[1:])
		if err != nil || id <= 1 {
			log.Fatalf("%s: no program for the guard: %q", name, lines.Text())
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

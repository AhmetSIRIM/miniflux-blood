package programs

import (
	"bytes"
	"errors"
	"log"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if err := Watch("test"); err != nil {
		log.Fatal(err)
	}
	os.Exit(m.Run())
}

func nothing() string { return "a test" }

func TestAChildDoesNotKeepItsParentRunning(t *testing.T) {
	var output bytes.Buffer
	command := exec.Command("sh", "-c", "sleep 20 & echo $!")
	command.Stdout = &output
	started := time.Now()
	if err := Run(command, time.Minute, nothing); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(started); took > 10*time.Second {
		t.Fatalf("the program ends after %s", took)
	}
	id, err := strconv.Atoi(strings.TrimSpace(output.String()))
	if err != nil {
		t.Fatal(err)
	}
	for start := time.Now(); syscall.Kill(id, 0) == nil; time.Sleep(10 * time.Millisecond) {
		if time.Since(start) > 5*time.Second {
			t.Fatal("the child still runs")
		}
	}
}

func TestAProgramHasOnlyItsTime(t *testing.T) {
	started := time.Now()
	err := Run(exec.Command("sleep", "20"), 200*time.Millisecond, nothing)
	if !errors.Is(err, ErrTime) || time.Since(started) > 10*time.Second {
		t.Fatalf("after %s: %v", time.Since(started), err)
	}
}

func TestTheEndOfAProgramLeavesAnotherOneWithItsNumber(t *testing.T) {
	command := exec.Command("sleep", "0.2")
	p, err := Start(command, time.Minute, nothing)
	if err != nil {
		t.Fatal(err)
	}
	other := &Program{}
	all.Lock()
	all.running[command.Process.Pid] = other
	all.Unlock()
	if err := p.Wait(); err != nil {
		t.Fatal(err)
	}
	all.Lock()
	defer all.Unlock()
	if all.running[command.Process.Pid] != other {
		t.Fatal("the other program is forgotten")
	}
	delete(all.running, command.Process.Pid)
}

func TestAChildInAnotherGroupDoesNotKeepItsParentRunning(t *testing.T) {
	var output bytes.Buffer
	// The program ends when its child has written its number, which the child does when it has left the group.
	command := exec.Command("sh", "-c", `perl -e 'setpgrp(0, 0); $| = 1; print "$$\n"; print STDERR "x\n"; close STDERR; sleep 20' 2>&3 & read line <&4`)
	command.Stdout = &output
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	command.ExtraFiles = []*os.File{writer, reader}
	started := time.Now()
	err = Run(command, time.Minute, nothing)
	if took := time.Since(started); took > 15*time.Second || !errors.Is(err, exec.ErrWaitDelay) {
		t.Fatalf("the program ends after %s: %v", took, err)
	}
	// Nobody else ends it.
	id, err := strconv.Atoi(strings.TrimSpace(output.String()))
	if err != nil {
		t.Fatal(err)
	}
	syscall.Kill(id, syscall.SIGKILL)
}

func TestAProgramThatIsOnlyStoppedHasNotEnded(t *testing.T) {
	p, err := Start(exec.Command("sleep", "1"), time.Minute, nothing)
	if err != nil {
		t.Fatal(err)
	}
	id := p.command.Process.Pid
	if err := syscall.Kill(id, syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() { result <- p.Wait() }()
	select {
	case err := <-result:
		t.Fatalf("it counts as ended: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := syscall.Kill(id, syscall.SIGCONT); err != nil {
		t.Fatal(err)
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
}

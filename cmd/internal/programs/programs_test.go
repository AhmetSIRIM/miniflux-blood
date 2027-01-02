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
	command := exec.Command("sh", "-c", `perl -e 'setpgrp(0, 0); print "$$\n"; close STDERR; $| = 1; sleep 20' & sleep 0.5`)
	command.Stdout = &output
	started := time.Now()
	err := Run(command, time.Minute, nothing)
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

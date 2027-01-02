package main

import (
	"errors"
	"fmt"
	"os/exec"
	"testing"

	"github.com/AhmetSIRIM/miniflux-blood/cmd/internal/programs"
)

func TestAStopForTheMemoryIsNoOrdinaryEnd(t *testing.T) {
	failed := exec.Command("false").Run()
	if err := errors.Join(ending(nil), ending(failed)); err != nil || failed == nil {
		t.Fatalf("%v: %v", failed, err)
	}
	if err := ending(fmt.Errorf("a program: %w", programs.ErrMemory)); !errors.Is(err, programs.ErrMemory) {
		t.Fatal(err)
	}
}

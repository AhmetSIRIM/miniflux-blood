package main

import (
	"os"
	"slices"
	"strings"
	"testing"
)

// Every part runs in a job of its own, so one that is missing there would never run.
func TestPullRequestsRunEveryPart(t *testing.T) {
	workflow, err := os.ReadFile("../../.github/workflows/check.yml")
	if err != nil {
		t.Fatal(err)
	}
	_, list, found := strings.Cut(string(workflow), "        part: [")
	list, _, closed := strings.Cut(list, "]")
	if !found || !closed {
		t.Fatal("the workflow has no list of parts")
	}
	if run := strings.Split(list, ", "); !slices.Equal(run, parts) {
		t.Errorf("the workflow runs %q, and there are %q", run, parts)
	}
}

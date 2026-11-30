package main

import (
	"reflect"
	"testing"

	"github.com/agmonetti/picklock/internal/tui"
)

func TestRestartArgs(t *testing.T) {
	got := restartArgs("/usr/local/bin/picklock", []string{"--update", "--read-only", "--update-result=/tmp/x.txt", "./demo.db"})
	want := []string{"/usr/local/bin/picklock", "--read-only", "./demo.db"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("restartArgs = %v, want %v", got, want)
	}
}

func TestHandleProgramExitNoRestartByDefault(t *testing.T) {
	called := false
	origRestart := runRestart
	t.Cleanup(func() { runRestart = origRestart })
	runRestart = func(string, []string) error {
		called = true
		return nil
	}

	m := tui.New()
	if err := handleProgramExit(m, nil, []string{"./demo.db"}); err != nil {
		t.Fatalf("handleProgramExit error: %v", err)
	}
	if called {
		t.Fatal("runRestart must not be called when ShouldRestart() is false")
	}
}

package main

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestResumeNewestFirst(t *testing.T) {
	data := t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	t.Setenv("LOCALAPPDATA", data)
	cwd, project, err := launchProject(".")
	if err != nil {
		t.Fatal(err)
	}
	// Directory order puts the older session first.
	for i, id := range []string{"aaa", "bbb"} {
		dir := filepath.Join(storage(), id)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		s := Session{Version: 4, Agent: codexAgent, ID: id, StartDir: cwd, Project: project, Created: time.Unix(int64(i), 0)}
		if err := saveSession(dir, s); err != nil {
			t.Fatal(err)
		}
	}

	for _, all := range []bool{false, true} {
		var output strings.Builder
		p := setupPrompt{bufio.NewReader(strings.NewReader("1\n")), &output}
		got, err := pickResumeSession(p, all)
		if err != nil || got.ID != "bbb" || !strings.Contains(output.String(), "1. bbb ") {
			t.Errorf("all=%t: picked %q, err %v\n%s", all, got.ID, err, output.String())
		}
	}
}

func TestPickResumeSessionByID(t *testing.T) {
	data := t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	t.Setenv("LOCALAPPDATA", data)
	id := "abcdef0123456789abcdef01"
	dir := filepath.Join(storage(), id)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := saveSession(dir, Session{Version: 4, Agent: codexAgent, ID: id, StartDir: data}); err != nil {
		t.Fatal(err)
	}

	// Reject an ID outside the current view and a prefix in the global view.
	input := id + "\na\n" + id[:8] + "\n" + id + "\n"
	var output strings.Builder
	p := setupPrompt{bufio.NewReader(strings.NewReader(input)), &output}
	got, err := pickResumeSession(p, false)
	if err != nil || got.ID != id || strings.Count(output.String(), "Invalid input") != 2 {
		t.Fatalf("picked %q, err %v\n%s", got.ID, err, output.String())
	}
}

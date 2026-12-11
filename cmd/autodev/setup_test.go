package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestSetupSavesConfig(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)
	t.Setenv("PATH", root)
	executable := filepath.Join(root, "custom-codex")
	if err := os.WriteFile(executable, []byte("#!/bin/sh\n"), 0700); err != nil {
		t.Fatal(err)
	}

	input := strings.NewReader("9\n\nrelative/path\n" + executable + "\n-1\n4\n1\n1\n5\n2\n2\n3\n\n")
	var output bytes.Buffer
	proceed, err := runSetup(configPath(), input, &output)
	if err != nil || !proceed {
		t.Fatalf("setup did not proceed: %v\n%s", err, &output)
	}
	effective, global, err := loadConfig("", "")
	if err != nil || effective != global {
		t.Fatalf("load saved config: %v", err)
	}
	if global.DefaultAgent != codexAgent || global.Workers != 4 || global.Reviewers != 1 ||
		global.Retries != 5 || global.Subagents != 2 || global.Visual || global.Desktop != "disabled" {
		t.Fatalf("unexpected user config: %+v", global)
	}
	if resolved, err := executableFor(codexAgent, effective); err != nil || resolved != executable {
		t.Fatalf("custom executable resolution: %q, %v", resolved, err)
	}
}

func TestSetupCancellation(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "config.toml")
	t.Setenv("PATH", root)
	if err := os.WriteFile(filepath.Join(root, "codex"), []byte("#!/bin/sh\n"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{"", "\n\n\n\n", "\n\n\n\n2\n"} {
		var output bytes.Buffer
		if proceed, err := runSetup(path, strings.NewReader(input), &output); err != nil || proceed {
			t.Fatalf("cancel: proceed=%t, %v\n%s", proceed, err, &output)
		}
		if files, err := os.ReadDir(root); err != nil || len(files) != 1 || files[0].Name() != "codex" {
			t.Fatalf("cancellation left files: %v, %v", files, err)
		}
	}
}

func TestConcurrentSetupDoesNotOverwrite(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)
	t.Setenv("PATH", root)
	if err := os.WriteFile(filepath.Join(root, "codex"), []byte("#!/bin/sh\n"), 0700); err != nil {
		t.Fatal(err)
	}

	var jobs sync.WaitGroup
	outputs := make([]bytes.Buffer, 2)
	for i := range outputs {
		jobs.Add(1)
		go func(i int) {
			defer jobs.Done()
			input := strings.NewReader([]string{"\n1\n\n\n\n", "\n2\n\n\n\n"}[i])
			if proceed, err := runSetup(configPath(), input, &outputs[i]); err != nil || !proceed {
				t.Errorf("setup %d: proceed=%t, %v", i, proceed, err)
			}
		}(i)
	}
	jobs.Wait()
	_, global, err := loadConfig("", "")
	if err != nil || global.Reviewers != defaultConfig().Reviewers || global.Workers < 1 || global.Workers > 2 {
		t.Fatalf("load winning configuration: %+v, %v", global, err)
	}
	if !strings.Contains(outputs[global.Workers-1].String(), "Saved "+configPath()) ||
		!strings.Contains(outputs[2-global.Workers].String(), "Another configuration already exists") {
		t.Fatalf("unexpected setup results: %s\n%s", &outputs[0], &outputs[1])
	}
	entries, err := os.ReadDir(filepath.Dir(configPath()))
	if err != nil || len(entries) != 1 || entries[0].Name() != "config.toml" {
		t.Fatalf("setup left unexpected files: %v, %v", entries, err)
	}
}

func TestSetupMissingDeepSeekTUI(t *testing.T) {
	root := t.TempDir()
	t.Setenv("PATH", root)
	if err := os.WriteFile(filepath.Join(root, "dsh"), []byte("#!/bin/sh\necho "+dshVersion+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "config.toml")
	var output bytes.Buffer
	proceed, err := runSetup(path, strings.NewReader("2\n\n2\n\n\n1\n4\n\n"), &output)
	if err != nil || proceed || !strings.Contains(output.String(), "DeepSeek TUI installation") {
		t.Fatalf("missing TUI should allow save and exit: %v\n%s", err, &output)
	}
	got := defaultConfig()
	if err := decodeConfig(path, &got, true); err != nil {
		t.Fatal(err)
	}
	want := defaultConfig()
	want.DefaultAgent, want.Retries = dshAgent, 4
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

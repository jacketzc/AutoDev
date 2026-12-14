//go:build linux

package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"golang.org/x/sys/unix"
)

func makeFIFO(t *testing.T, path string, mode uint32) error { return unix.Mkfifo(path, mode) }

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
	proceed, err := runSetup(configPath(), input, &output, "", "", "")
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
		if proceed, err := runSetup(path, strings.NewReader(input), &output, "", "", ""); err != nil || proceed {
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
			if proceed, err := runSetup(configPath(), input, &outputs[i], "", "", ""); err != nil || !proceed {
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

func TestSetupMissingDeepSeek(t *testing.T) {
	root := t.TempDir()
	t.Setenv("PATH", root)
	path := filepath.Join(root, "config.toml")
	var output bytes.Buffer
	proceed, err := runSetup(path, strings.NewReader("2\n\n2\n\n\n1\n4\n\n"), &output, "", "", "")
	if err != nil || proceed || !strings.Contains(output.String(), `deepseek executable "dsh"`) {
		t.Fatalf("missing DSH should allow save and exit: %v\n%s", err, &output)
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

func TestSetupRejectsInvalidOverridesBeforePrompt(t *testing.T) {
	root := t.TempDir()
	config := filepath.Join(root, "config.toml")
	override := filepath.Join(root, ".autodev.toml")
	for _, content := range []string{"invalid TOML", "[agents.codex]\nexecutable = '/untrusted/path'", "default_agent = 'unknown'"} {
		if err := os.WriteFile(override, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		for _, scope := range [][2]string{{root, ""}, {"", override}} {
			var output bytes.Buffer
			proceed, err := runSetup(config, strings.NewReader(""), &output, scope[0], scope[1], "")
			if err == nil || proceed || output.Len() != 0 {
				t.Fatalf("invalid override should fail before prompts: %t, %v, %s", proceed, err, &output)
			}
			if _, err := os.Stat(config); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("unexpected config file: %v", err)
			}
		}
	}
}

func TestSetupStartsEffectiveAgentWithUnavailableDefault(t *testing.T) {
	root := t.TempDir()
	t.Setenv("PATH", root)
	if err := os.WriteFile(filepath.Join(root, "codex"), []byte("#!/bin/sh\n"), 0700); err != nil {
		t.Fatal(err)
	}
	override := filepath.Join(root, "override.toml")
	if err := os.WriteFile(override, []byte("default_agent = 'codex'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, source := range []struct{ explicit, selected string }{{override, ""}, {"", codexAgent}} {
		config := filepath.Join(t.TempDir(), "config.toml")
		var output bytes.Buffer
		input := strings.NewReader("2\n\n3\n\n\n\n\n")
		proceed, err := runSetup(config, input, &output, "", source.explicit, source.selected)
		if err != nil || !proceed {
			t.Fatalf("available session agent should proceed: %v\n%s", err, &output)
		}
		got := defaultConfig()
		if err := decodeConfig(config, &got, true); err != nil || got.DefaultAgent != dshAgent {
			t.Fatalf("saved default should be DeepSeek: %+v, %v", got, err)
		}
	}
}

func TestSetupInterruptAfterRename(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "config.toml")
	data := []byte("default_agent = 'codex'\n")
	err := saveSetupConfig(path, data, func(temp, destination string) error {
		if err := renameNewConfig(temp, destination); err != nil {
			return err
		}
		return unix.Kill(os.Getpid(), unix.SIGINT)
	})
	if !errors.Is(err, errSetupCancelled) {
		t.Fatalf("interrupt after rename must cancel launch: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("interrupt left incomplete config: %q, %v", got, err)
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 1 {
		t.Fatalf("interrupt left unexpected files: %v, %v", entries, err)
	}
}

func TestSetupChecksCodexLauncher(t *testing.T) {
	root := t.TempDir()
	t.Setenv("PATH", root)
	if err := os.WriteFile(filepath.Join(root, "codex"), []byte("#!/usr/bin/env codex-test-missing-runtime\n"), 0700); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	proceed, err := runSetup(filepath.Join(root, "config.toml"), strings.NewReader("\n\n2\n\n\n\n\n"), &output, "", "", "")
	if err != nil || proceed || !strings.Contains(output.String(), "codex-test-missing-runtime") {
		t.Fatalf("unrunnable launcher must allow save and exit: %t, %v\n%s", proceed, err, &output)
	}
}

func TestSetupChecksDeepSeekPathBeforeExecuting(t *testing.T) {
	root := t.TempDir()
	t.Setenv("TMPDIR", root)
	t.Setenv("PATH", root)
	if err := os.WriteFile(filepath.Join(root, "dsh"), []byte("#!/bin/sh\necho executed-dsh >&2\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	proceed, err := runSetup(filepath.Join(root, "config.toml"), strings.NewReader("2\n\n2\n\n\n\n2\n"), &output, "", "", "")
	if err != nil || proceed || !strings.Contains(output.String(), "inside native sandbox writable root") ||
		strings.Contains(output.String(), "executed-dsh") {
		t.Fatalf("untrusted DSH launcher must not execute: %t, %v\n%s", proceed, err, &output)
	}
}

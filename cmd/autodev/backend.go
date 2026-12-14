package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const dshVersion = "0.2.2-rc.5"
const dshTUIVersion = "0.20.2"

var errDSHUnsupported = errors.New("DeepSeek Harness (DSH) unavailable on Windows; use Codex")

// DSH ships two model routes: the DeepSeek subscription account (OAuth) and
// the official Messages API, which an operator may point at a gateway.
const (
	dshAccountProvider  = "deepseek-account"
	dshOfficialProvider = "deepseek-official"
)

// dshRoute is the native model route every DSH launch uses.
type dshRoute struct {
	Provider, Model, BaseURL string
}

func (r dshRoute) normalized() dshRoute {
	if r.Provider == "" {
		r.Provider = dshAccountProvider
	}
	if r.Model == "" {
		r.Model = dshProfileDefaultModel
	}
	return r
}

func dshModelRoute(c Config) dshRoute {
	return dshRoute{
		Provider: c.Agents.DeepSeek.Provider,
		Model:    c.Agents.DeepSeek.Model,
		BaseURL:  c.Agents.DeepSeek.BaseURL,
	}.normalized()
}

func validateDSHRoute(provider, model, baseURL string) error {
	switch provider {
	case "", dshAccountProvider, dshOfficialProvider:
	default:
		return fmt.Errorf("agents.deepseek.provider must be %s or %s", dshAccountProvider, dshOfficialProvider)
	}
	if model != "" && !dshHeadlessOption(model) {
		return errors.New("agents.deepseek.model must be a model ID")
	}
	if baseURL != "" {
		parsed, err := url.Parse(baseURL)
		if err != nil || parsed.Scheme != "http" && parsed.Scheme != "https" ||
			parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
			return errors.New("agents.deepseek.base_url must be an HTTP(S) root without credentials, query or fragment")
		}
		if provider != dshOfficialProvider {
			return errors.New("agents.deepseek.base_url requires provider = deepseek-official")
		}
	}
	return nil
}

func validAgent(agent string) bool {
	return agent == codexAgent || agent == dshAgent
}

func executableFor(agent string, c Config) (string, error) {
	path, err := lookupAgentExecutable(agent, c)
	if err == nil && agent == dshAgent {
		err = probeAgentVersion(agent, path)
	}
	if err != nil {
		return "", err
	}
	return path, nil
}

func lookupAgentExecutable(agent string, c Config) (string, error) {
	var name string
	switch agent {
	case codexAgent:
		name = c.Agents.Codex.Executable
	case dshAgent:
		if !supportsDSH {
			return "", errDSHUnsupported
		}
		name = c.Agents.DeepSeek.Executable
	default:
		return "", fmt.Errorf("unknown agent %q (choose codex or deepseek)", agent)
	}
	if name == "" || (!filepath.IsAbs(name) && filepath.Base(name) != name) {
		return "", fmt.Errorf("%s executable must be a program name or absolute path", agent)
	}
	path, err := agentPath(name)
	if err != nil {
		return "", fmt.Errorf("%s executable %q: %w", agent, name, err)
	}
	return path, nil
}

func probeAgentVersion(agent, path string) error {
	name := "Codex"
	if agent == dshAgent {
		name = "DeepSeek Harness"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "--version")
	cmd.WaitDelay = time.Second // A launcher child may inherit the output pipes.
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			if detail := strings.TrimSpace(string(exit.Stderr)); detail != "" {
				return fmt.Errorf("cannot check %s version: %w: %s", name, err, detail)
			}
		}
		return fmt.Errorf("cannot check %s version: %w", name, err)
	}
	if version := strings.TrimSpace(string(out)); agent == dshAgent && version != dshVersion {
		return fmt.Errorf("incompatible DeepSeek Harness version %q, expected %s", version, dshVersion)
	}
	return nil
}

func nativeDSHModules(executable string, c Config) (string, error) {
	path := c.Agents.DeepSeek.TUIModules
	if path == "" {
		launcher, err := canonical(executable)
		if err != nil {
			return "", err
		}
		path = filepath.Join(filepath.Dir(launcher), "node_modules")
	}
	if !filepath.IsAbs(path) {
		return "", errors.New("agents.deepseek.tui_modules must be an absolute path")
	}
	path, err := canonical(path)
	if err != nil {
		return "", fmt.Errorf("DeepSeek TUI installation (agents.deepseek.tui_modules): %w", err)
	}
	for pkg, version := range map[string]string{
		"@deepseek-ai/dsh":              dshVersion,
		"@deepseek-harness-tui/dsh-tui": dshTUIVersion,
	} {
		data, err := os.ReadFile(filepath.Join(path, pkg, "package.json"))
		if err != nil {
			return "", fmt.Errorf("DeepSeek TUI installation: %w", err)
		}
		var metadata struct{ Name, Version string }
		if json.Unmarshal(data, &metadata) != nil || metadata.Name != pkg || metadata.Version != version {
			return "", fmt.Errorf("incompatible %s in %s, expected %s", pkg, path, version)
		}
	}
	return path, nil
}

func dshCredentials(c Config) (string, error) {
	path := c.Agents.DeepSeek.Credentials
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		path = filepath.Join(home, ".dsh", ".credentials.yaml")
	}
	if !filepath.IsAbs(path) {
		return "", errors.New("agents.deepseek.credentials must be an absolute path")
	}
	file, err := os.Stat(path)
	if err != nil || !file.Mode().IsRegular() {
		return "", errors.New("DeepSeek native login store is unavailable; sign in with DSH and configure its store path")
	}
	return canonical(path)
}

package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

//go:embed dsh_headless_assets/*
var dshHeadlessAssets embed.FS

const dshHeadlessVersion = "0.2.2-rc.5"
const dshProfileDefaultModel = "deepseek-v4-flash"

type dshHeadlessPolicy struct {
	Packages, NodeDir, Mode, Tree, Scratch, Home string
	ToolPath                                     string
	ReadOnly, ReadWrite                          []string
}

func dshHeadlessPaths(dir string, r Run) (home, launch string, err error) {
	if !identifier.MatchString(r.ID) || (r.Task != "" && !identifier.MatchString(r.Task)) {
		return "", "", errors.New("invalid DSH run or task ID")
	}
	if r.Role != "worker" && r.Role != "reviewer" || r.Role == "worker" && r.Task == "" {
		return "", "", errors.New("DSH headless requires a Worker or Reviewer")
	}
	if r.Image != "" {
		return "", "", errors.New("DSH headless does not support visual review")
	}
	if r.Resume != "" && !validDSHSessionID(r.Resume) {
		return "", "", errors.New("invalid DSH native resume ID")
	}
	tree, err := canonical(r.Tree)
	if err != nil || tree != r.Tree {
		return "", "", errors.New("DSH headless requires a canonical worktree")
	}
	root, err := canonical(dir)
	if err != nil || root != dir || dshUnder(dir, tree) {
		return "", "", errors.New("DSH headless requires canonical state outside the worktree")
	}
	state := filepath.Join(dir, "dsh-headless")
	home = filepath.Join(state, "sessions", r.Role, hashKey(r.Task+"\x00"+tree))
	return home, filepath.Join(state, "launches", r.ID), nil
}

func dshUnder(path, root string) bool {
	return path == root || strings.HasPrefix(path, strings.TrimRight(root, "/")+"/")
}

func dshHeadlessArgs(executable, launch string, r Run) []string {
	mode := "workspace-write"
	if r.Role == "reviewer" {
		mode = "read-only"
	}
	args := []string{executable, "headless", "--patch", filepath.Join(launch, "profile.yml"),
		"--permission-mode", mode, "--approval-policy", "never", "--json"}
	if r.Role == "worker" {
		args = append(args, "--add-dir", filepath.Join(launch, "scratch"))
	}
	if r.Resume != "" {
		args = append(args, "--session-id", r.Resume)
	}
	return append(args, "-")
}

func prepareDSHHeadless(dir string, r Run, executable, credentials string, route dshRoute) ([]string, error) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		return nil, errors.New("DSH headless tool confinement requires Linux x86-64")
	}
	home, launch, err := dshHeadlessPaths(dir, r)
	if err != nil {
		return nil, err
	}
	if !filepath.IsAbs(credentials) {
		return nil, errors.New("DSH headless requires an absolute trusted credential store reference")
	}
	credentials, err = filepath.EvalSymlinks(credentials)
	if err != nil {
		return nil, errors.New("DSH credential store is unavailable; sign in through the native interface")
	}
	if file, err := os.Stat(credentials); err != nil || !file.Mode().IsRegular() {
		return nil, errors.New("DSH credential store must be a regular file")
	}
	executable, packages, err := dshHeadlessInstall(executable)
	if err != nil {
		return nil, err
	}
	nodeDir, err := dshHeadlessNode()
	if err != nil {
		return nil, err
	}
	if !dshHeadlessOption(r.Model) {
		return nil, errors.New("invalid DSH model ID")
	}
	switch r.Effort {
	case "", "off", "low", "high", "max":
	default:
		return nil, errors.New("DSH reasoning effort must be off, low, high, or max")
	}

	common, err := git(r.Tree, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return nil, fmt.Errorf("DSH headless Git metadata: %w", err)
	}
	common, err = canonical(common)
	if err != nil || dshUnder(dir, common) {
		return nil, errors.New("DSH headless needs a separate Git metadata directory")
	}
	policy := dshHeadlessPolicy{
		Packages: packages, NodeDir: nodeDir, Mode: "read-only", Tree: r.Tree,
		Scratch: filepath.Join(launch, "scratch"),
		Home:    filepath.Join(home, "os-home"),
		ReadOnly: []string{
			"/usr", "/bin", "/sbin", "/lib", "/lib64",
			"/etc/ld.so.cache", "/etc/localtime", "/etc/passwd", "/etc/group", "/etc/nsswitch.conf",
			"/dev/zero", "/dev/random", "/dev/urandom",
			r.Tree, common,
		},
		ReadWrite: []string{"/dev/null"},
	}
	toolBins := []string{nodeDir, "/usr/local/bin", "/usr/bin", "/bin"}
	policy.ReadOnly = append(policy.ReadOnly, nodeDir)
	if npm := filepath.Join(filepath.Dir(nodeDir), "lib", "node_modules", "npm"); dshDirectory(npm) {
		policy.ReadOnly = append(policy.ReadOnly, npm)
	}
	if goBin, err := exec.LookPath("go"); err == nil {
		if goBin, err = canonical(goBin); err == nil {
			goRoot := filepath.Dir(filepath.Dir(goBin))
			if dshDirectory(filepath.Join(goRoot, "pkg", "tool")) && dshDirectory(filepath.Join(goRoot, "src", "runtime")) {
				policy.ReadOnly = append(policy.ReadOnly, goRoot)
				toolBins = append(toolBins, filepath.Dir(goBin))
			}
		}
	}
	policy.ToolPath = strings.Join(toolBins, string(os.PathListSeparator))
	if r.Role == "worker" {
		if dshUnder(common, r.Tree) {
			return nil, errors.New("DSH Worker requires a linked worktree with shared Git metadata outside it")
		}
		policy.Mode = "workspace-write"
		policy.ReadWrite = append(policy.ReadWrite, r.Tree, policy.Scratch)
	}
	for _, path := range append(slices.Clone(policy.ReadOnly), policy.ReadWrite...) {
		physical, err := filepath.EvalSymlinks(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("cannot resolve DSH tool permission boundary: %w", err)
		}
		if dshUnder(credentials, path) || err == nil && dshUnder(credentials, physical) {
			return nil, errors.New("DSH credential store overlaps files readable by tools")
		}
		if dshUnder(dir, path) || err == nil && dshUnder(dir, physical) {
			return nil, errors.New("DSH tool permissions would expose managed state")
		}
	}
	if r.Resume != "" {
		// Only the native --session-id lookup may adopt an ID. This home is
		// stable for exactly this AutoDev session, role, task, and worktree.
		if _, err := os.Stat(filepath.Join(home, "harness", "sessions")); err != nil {
			return nil, errors.New("original DSH headless state is unavailable for exact resume")
		}
	}
	if err := os.MkdirAll(filepath.Join(home, "harness"), 0700); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(policy.Home, 0700); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(launch), 0700); err != nil {
		return nil, err
	}
	if err := os.Mkdir(launch, 0700); err != nil {
		return nil, err
	}
	if err := os.Mkdir(policy.Scratch, 0700); err != nil {
		return nil, err
	}
	profile, err := dshHeadlessAssets.ReadFile("dsh_headless_assets/profile.yml")
	if err != nil {
		return nil, err
	}
	route = route.normalized()
	model := r.Model
	if model == "" {
		// The native patch replaces this plugin's config, which requires a model.
		model = route.Model
	}
	config := fmt.Sprintf("\n- id: credentials\n  disabled: false\n  config:\n    path: %s\n    watch: false\n",
		dshYAMLString(credentials))
	if route.Provider == dshOfficialProvider {
		config += fmt.Sprintf("- id: %s\n  disabled: true\n- id: llm-deepseek\n  disabled: false\n", dshAccountProvider)
		if route.BaseURL != "" {
			config += "  config:\n    baseURL: " + dshYAMLString(route.BaseURL) + "\n"
		}
	}
	config += fmt.Sprintf("- id: agent-default-model\n  config:\n    provider: %s\n    model: %s\n",
		dshYAMLString(route.Provider), dshYAMLString(model))
	if r.Effort != "" {
		config += "    reasoningEffort: " + dshYAMLString(r.Effort) + "\n"
	}
	if err := os.WriteFile(filepath.Join(launch, "profile.yml"), append(profile, config...), 0600); err != nil {
		return nil, err
	}
	for _, name := range []string{"isolate.mjs", "isolate.py"} {
		data, err := dshHeadlessAssets.ReadFile("dsh_headless_assets/" + name)
		if err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(launch, name), data, 0600); err != nil {
			return nil, err
		}
	}
	if err := writeJSON(filepath.Join(launch, "policy.json"), policy); err != nil {
		return nil, err
	}
	return dshHeadlessArgs(executable, launch, r), nil
}

func dshDirectory(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func dshYAMLString(s string) string {
	quoted, _ := json.Marshal(s)
	return string(quoted)
}

func dshHeadlessOption(s string) bool {
	return len(s) <= 128 && strings.IndexFunc(s, func(c rune) bool {
		return !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
			strings.ContainsRune("._-:/", c))
	}) == -1
}

func dshHeadlessInstall(executable string) (string, string, error) {
	if executable == "" {
		executable = "dsh"
	}
	path, err := exec.LookPath(executable)
	if err != nil {
		return "", "", fmt.Errorf("DSH executable unavailable: %w", err)
	}
	path, err = canonical(path)
	if err != nil {
		return "", "", err
	}
	for base := filepath.Dir(path); base != "/"; base = filepath.Dir(base) {
		for _, packages := range []string{filepath.Join(base, "node_modules", "@deepseek-ai"), base} {
			var pkg struct{ Name, Version string }
			if readJSON(filepath.Join(packages, "dsh", "package.json"), &pkg) != nil || pkg.Name != "@deepseek-ai/dsh" {
				continue
			}
			if pkg.Version != dshHeadlessVersion {
				return "", "", fmt.Errorf("DSH headless requires version %s, found %s", dshHeadlessVersion, pkg.Version)
			}
			return path, packages, nil
		}
	}
	return "", "", errors.New("DSH headless cannot locate the official DSH package beside the executable")
}

func dshHeadlessNode() (string, error) {
	var candidates []string
	if path, err := exec.LookPath("node"); err == nil {
		candidates = append(candidates, path)
	}
	if home, err := os.UserHomeDir(); err == nil {
		paths, _ := filepath.Glob(filepath.Join(home, ".nvm", "versions", "node", "*", "bin", "node"))
		for i := len(paths) - 1; i >= 0; i-- {
			candidates = append(candidates, paths[i])
		}
	}
	for _, candidate := range candidates {
		path, err := canonical(candidate)
		if err != nil {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		cmd := exec.CommandContext(ctx, path, "--version")
		cmd.Env = []string{"PATH=/usr/bin:/bin"}
		output, err := cmd.Output()
		cancel()
		version := strings.TrimPrefix(strings.TrimSpace(string(output)), "v")
		major, _, _ := strings.Cut(version, ".")
		if n, conv := strconv.Atoi(major); err == nil && conv == nil && n >= 24 {
			return filepath.Dir(path), nil
		}
	}
	return "", errors.New("DSH headless requires a trusted Node.js 24 or later installation")
}

func dshHeadlessCommand(dir string, r Run) (*exec.Cmd, error) {
	home, launch, err := dshHeadlessPaths(dir, r)
	if err != nil {
		return nil, err
	}
	if len(r.Args) == 0 || !filepath.IsAbs(r.Args[0]) || !slices.Equal(r.Args, dshHeadlessArgs(r.Args[0], launch, r)) {
		return nil, errors.New("invalid saved DSH headless command")
	}
	executable, packages, err := dshHeadlessInstall(r.Args[0])
	if err != nil {
		return nil, err
	}
	var policy dshHeadlessPolicy
	if err := readJSON(filepath.Join(launch, "policy.json"), &policy); err != nil {
		return nil, fmt.Errorf("DSH headless isolation policy unavailable: %w", err)
	}
	if executable != r.Args[0] || policy.Packages != packages || policy.Tree != r.Tree ||
		policy.Mode != r.Args[5] || policy.Scratch != filepath.Join(launch, "scratch") ||
		policy.Home != filepath.Join(home, "os-home") || !filepath.IsAbs(policy.NodeDir) {
		return nil, errors.New("saved DSH headless isolation policy does not match the run")
	}
	cmd := exec.Command(executable, r.Args[1:]...)
	cmd.Dir = r.Tree
	cmd.Env = []string{
		"PATH=" + policy.NodeDir + ":/usr/local/bin:/usr/bin:/bin",
		"HOME=" + policy.Home,
		"XDG_CONFIG_HOME=" + filepath.Join(policy.Home, ".config"),
		"XDG_DATA_HOME=" + filepath.Join(policy.Home, ".local", "share"),
		"XDG_CACHE_HOME=" + filepath.Join(policy.Home, ".cache"),
		"DSH_HOME=" + filepath.Join(home, "harness"),
		"DSH_TELEMETRY_MODE=DISABLED",
		"DSH_TELEMETRY_DISABLED=1",
		"DSH_PERMISSION_MODE=" + policy.Mode,
		"NODE_OPTIONS=--import=" + (&url.URL{Scheme: "file", Path: filepath.Join(launch, "isolate.mjs")}).String(),
		"LANG=C.UTF-8",
	}
	for _, key := range []string{"http_proxy", "HTTP_PROXY", "https_proxy", "HTTPS_PROXY", "no_proxy", "NO_PROXY", "NODE_EXTRA_CA_CERTS", "SSL_CERT_FILE", "SSL_CERT_DIR"} {
		if value, ok := os.LookupEnv(key); ok {
			cmd.Env = append(cmd.Env, key+"="+value)
		}
	}
	prompt := r.Prompt + "\nUse the confined Bash tool for filesystem inspection and local tests. " +
		"Managed DSH roles have no network, delegation, or external tools.\n"
	if r.Role == "reviewer" {
		prompt += fmt.Sprintf("\nReview exact base commit %s and target commit %s. Return one JSON object matching this schema, without Markdown fences or surrounding text.\n%s\n", r.Base, r.Head, reviewSchema)
	}
	cmd.Stdin = strings.NewReader(prompt)
	return cmd, nil
}

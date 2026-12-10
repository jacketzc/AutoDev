package main

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

//go:embed dsh_proxy/proxy.mjs
var dshProxyPlugin []byte

//go:embed dsh_proxy/credentials.mjs
var dshProxyCredentials []byte

// prepareDSHProxy runs under the caller's proxy lease. The caller must only
// accept binding.json for this generation and the live process it starts.
func prepareDSHProxy(dir, tree, sessionID, expectedID, generation, instructions, bin, executable, tuiModules, credentials string) (*exec.Cmd, error) {
	if !identifier.MatchString(sessionID) || !identifier.MatchString(generation) || expectedID != "" && !threadID.MatchString(expectedID) {
		return nil, fmt.Errorf("invalid DSH Proxy session, generation, or native ID")
	}
	for _, path := range []string{bin, executable, tuiModules} {
		if !filepath.IsAbs(path) {
			return nil, fmt.Errorf("DSH Proxy requires absolute executable and installation paths")
		}
	}
	dir, err := canonical(dir)
	if err != nil {
		return nil, err
	}
	tree, err = canonical(tree)
	if err != nil {
		return nil, err
	}
	if filepath.Base(dir) != sessionID || dir == tree || !dshProxyContains(dir, tree) {
		return nil, fmt.Errorf("DSH Proxy worktree must be inside its assigned session directory")
	}
	bin, err = canonical(bin)
	if err != nil {
		return nil, fmt.Errorf("AutoDev executable: %w", err)
	}
	executable, err = canonical(executable)
	if err != nil {
		return nil, fmt.Errorf("DSH executable: %w", err)
	}
	modules, err := canonical(tuiModules)
	if err != nil {
		return nil, fmt.Errorf("DSH TUI installation: %w", err)
	}
	// The native Linux workspace-write sandbox can grant /tmp to Bash and
	// filesystem tools. Neither control files nor trusted executables may be
	// supplied from any of the native sandbox's ordinary writable roots.
	for _, path := range []string{dir, bin, executable, modules} {
		for _, writable := range []string{tree, "/tmp", os.TempDir()} {
			if root, err := canonical(writable); err == nil && dshProxyContains(root, path) {
				return nil, fmt.Errorf("trusted DSH Proxy path %s is inside native sandbox writable root %s", path, root)
			}
		}
	}
	for _, pkg := range []struct{ name, version string }{
		{"@deepseek-ai/dsh", "0.2.2-rc.5"},
		{"@deepseek-ai/dsh-tools", "0.2.2-rc.5"},
		{"@deepseek-ai/dsh-credentials-local", "0.2.2-rc.5"},
		{"@deepseek-harness-tui/dsh-tui", "0.20.2"},
	} {
		var manifest struct{ Name, Version string }
		if err := readJSON(filepath.Join(modules, pkg.name, "package.json"), &manifest); err != nil {
			return nil, fmt.Errorf("DSH Proxy requires %s@%s: %w", pkg.name, pkg.version, err)
		}
		if manifest.Name != pkg.name || manifest.Version != pkg.version {
			return nil, fmt.Errorf("DSH Proxy requires %s@%s, found %s@%s", pkg.name, pkg.version, manifest.Name, manifest.Version)
		}
	}
	if credentials != "" {
		if !filepath.IsAbs(credentials) {
			return nil, fmt.Errorf("DSH credential reference must be an absolute path")
		}
		credentials, err = canonical(credentials)
		if err != nil {
			return nil, fmt.Errorf("DSH credential reference: %w", err)
		}
		if dshProxyContains(tree, credentials) {
			return nil, fmt.Errorf("DSH credential reference must be outside the managed worktree")
		}
	}
	control := filepath.Join(dir, "dsh-proxy")
	home := filepath.Join(control, "home")
	dshHome := filepath.Join(control, "native")
	profile := filepath.Join(dshHome, "profiles", "dsh-tui")
	launch := filepath.Join(control, "launch-"+generation)
	for _, path := range []string{
		control, filepath.Join(control, "admissions"), home, filepath.Join(home, ".dsh-tui"),
		filepath.Join(home, ".config"), filepath.Join(home, ".local"), filepath.Join(home, ".local", "share"),
		filepath.Join(home, ".cache"), dshHome, filepath.Join(dshHome, "profiles"), profile, launch,
	} {
		if err := dshProxyPrivateDir(path); err != nil {
			return nil, err
		}
	}
	if err := dshProxyLinkModules(profile, modules); err != nil {
		return nil, err
	}
	plugin := filepath.Join(launch, "proxy.mjs")
	if err := atomicFile(plugin, dshProxyPlugin); err != nil {
		return nil, err
	}
	profilePackage := map[string]any{"name": "dsh-profile-dsh-tui", "private": true,
		"dsh": map[string]any{"profile": map[string]any{"bundles": []string{"@deepseek-ai/dsh-base", "@deepseek-harness-tui/dsh-tui"}}}}
	if err := writeJSON(filepath.Join(profile, "package.json"), profilePackage); err != nil {
		return nil, err
	}
	if err := atomicFile(filepath.Join(profile, "cordis.yml"), []byte("[]\n")); err != nil {
		return nil, err
	}
	onboarding := filepath.Join(home, ".dsh-tui", "onboarding.json")
	if _, err := os.Lstat(onboarding); os.IsNotExist(err) {
		if err := atomicFile(onboarding, []byte(`{"completed":true,"version":1}`)); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	tuiConfig := map[string]any{"backend": "dsh", "provider": "deepseek-account", "model": "deepseek-v4-flash", "effort": "low", "fullscreen": false,
		"modes": []map[string]any{{"id": "default", "plan": false, "sandbox": "workspace-write", "approval": "ask"}}}
	if expectedID != "" {
		tuiConfig["sessionId"] = expectedID
	}
	patch := []map[string]any{
		{"id": "dsh-tui-webserver", "disabled": true},
		{"id": "dsh-tui", "config": tuiConfig},
		{"insert": []map[string]any{{"id": "autodev-dsh-proxy", "name": plugin, "config": map[string]string{
			"control": control, "generation": generation,
			"toolsModule":  filepath.Join(modules, "@deepseek-ai/dsh-tools/lib/index.js"),
			"instructions": dshProxyInstructions + "\n" + instructions,
		}}}},
	}
	if credentials != "" {
		reader := filepath.Join(launch, "credentials.mjs")
		if err := atomicFile(reader, dshProxyCredentials); err != nil {
			return nil, err
		}
		patch = append(patch, map[string]any{"id": "dsh-tui-auth", "disabled": true},
			map[string]any{"id": "credentials", "disabled": true},
			map[string]any{"insert": []map[string]any{{"id": "autodev-dsh-credentials", "name": reader, "config": map[string]string{
				"path": credentials, "module": filepath.Join(modules, "@deepseek-ai/dsh-credentials-local/lib/index.js"),
			}}}})
	}
	patchPath := filepath.Join(launch, "profile.yml")
	if err := writeJSON(patchPath, patch); err != nil {
		return nil, err
	}
	launchEnv := dshProxyEnv("PATH", "TERM", "COLORTERM", "LANG", "LC_ALL", "LC_CTYPE", "TZ", "USER", "LOGNAME", "SHELL", "NO_COLOR")
	for key, value := range map[string]string{
		"HOME": home, "USERPROFILE": home, "DSH_HOME": dshHome, "DSH_TELEMETRY_MODE": "DISABLED",
		"DSH_PERMISSION_MODE": "workspace-write", "DSH_TUI_BACKEND": "dsh",
		"XDG_CONFIG_HOME": filepath.Join(home, ".config"), "XDG_DATA_HOME": filepath.Join(home, ".local", "share"),
		"XDG_CACHE_HOME": filepath.Join(home, ".cache"),
	} {
		launchEnv[key] = value
	}
	boot, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	probe := exec.CommandContext(boot, executable, "--version")
	probe.Dir, probe.Env = tree, dshProxyEnvList(launchEnv)
	output, err := probe.Output()
	if err != nil || strings.TrimSpace(string(output)) != "0.2.2-rc.5" {
		return nil, fmt.Errorf("DSH Proxy requires executable %s to report version 0.2.2-rc.5 (reported %q, error %v)", executable, strings.TrimSpace(string(output)), err)
	}
	grant := struct {
		SessionID, Generation, Tree, ExpectedID, Bin string
		Env                                          map[string]string
	}{sessionID, generation, tree, expectedID, bin, dshProxyEnv("PATH", "HOME", "XDG_DATA_HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "AUTODEV_CONFIG_FILE",
		"LANG", "LC_ALL", "LC_CTYPE", "TERM", "USER", "LOGNAME", "SHELL", "GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL", "TMPDIR")}
	if err := writeJSON(filepath.Join(control, "grant.json"), grant); err != nil {
		return nil, err
	}
	cmd := exec.Command(executable, "--profile", "dsh-tui", "--patch", patchPath)
	cmd.Dir, cmd.Env = tree, dshProxyEnvList(launchEnv)
	return cmd, nil
}

func dshProxyContains(root, path string) bool {
	inside, err := filepath.Rel(root, path)
	return err == nil && inside != ".." && !strings.HasPrefix(inside, ".."+string(os.PathSeparator))
}

func dshProxyPrivateDir(path string) error {
	if err := os.Mkdir(path, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	var stat unix.Stat_t
	if err := unix.Lstat(path, &stat); err != nil {
		return err
	}
	if stat.Mode&unix.S_IFMT != unix.S_IFDIR || stat.Mode&0777 != 0700 || stat.Uid != uint32(os.Getuid()) {
		return fmt.Errorf("DSH Proxy requires a private directory at %s", path)
	}
	return nil
}

func dshProxyLinkModules(profile, modules string) error {
	link := filepath.Join(profile, "node_modules")
	if err := os.Symlink(modules, link); err == nil {
		return nil
	} else if !os.IsExist(err) {
		return err
	}
	if destination, err := os.Readlink(link); err != nil || destination != modules {
		return fmt.Errorf("DSH Proxy profile modules differ from pinned installation at %s", modules)
	}
	return nil
}

func dshProxyEnv(keys ...string) map[string]string {
	env := make(map[string]string, len(keys))
	for _, key := range keys {
		if value, ok := os.LookupEnv(key); ok {
			env[key] = value
		}
	}
	return env
}

func dshProxyEnvList(env map[string]string) []string {
	list := make([]string, 0, len(env))
	for key, value := range env {
		list = append(list, key+"="+value)
	}
	return list
}

const dshProxyInstructions = `You are the AutoDev Proxy for a DeepSeek Harness session. For managed AutoDev operations call autodev_managed, passing the command and each argument separately in its args array. Use the ordinary AutoDev syntax without the executable, for example {"args":["agent","status"]}. Use this native tool for Worker and Reviewer starts, resumes, capture, integration, candidate preview and session notes. Read each result before taking the next action. Mutations ask for one-time native approval. Follow the existing scope of development authorization. Human acceptance and delivery are separate decisions. Native delegation, visual review, desktop automation and automatic approval are unavailable for this managed session. Follow the project instructions.`

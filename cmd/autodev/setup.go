package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
	"golang.org/x/sys/unix"
)

func firstRunConfig(project, explicit, selected string) (bool, error) {
	for _, stream := range []*os.File{os.Stdin, os.Stderr} {
		if _, err := unix.IoctlGetTermios(int(stream.Fd()), unix.TCGETS); err != nil {
			return true, nil
		}
	}
	path := configPath()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		return true, nil // Existing or inaccessible configuration follows normal loading.
	}
	return runSetup(path, os.Stdin, os.Stderr, project, explicit, selected)
}

var errSetupCancelled = errors.New("setup cancelled")

type setupPrompt struct {
	input  *bufio.Reader
	output io.Writer
}

func (p setupPrompt) ask(label, fallback string, valid func(string) bool) (string, error) {
	for {
		if fallback == "" {
			fmt.Fprintf(p.output, "%s: ", label)
		} else {
			fmt.Fprintf(p.output, "%s [%s]: ", label, fallback)
		}
		line, err := p.input.ReadString('\n')
		if errors.Is(err, io.EOF) {
			return "", errSetupCancelled
		}
		if err != nil {
			return "", err
		}
		value := strings.TrimSpace(line)
		if value == "" {
			value = fallback
		}
		if valid(value) {
			return value, nil
		}
		fmt.Fprintln(p.output, "Invalid input. Try again.")
	}
}

func (p setupPrompt) choose(label string, fallback int, options ...string) (int, error) {
	for i, option := range options {
		fmt.Fprintf(p.output, "  %d. %s\n", i+1, option)
	}
	value, err := p.ask(label, strconv.Itoa(fallback), func(value string) bool {
		n, err := strconv.Atoi(value)
		return err == nil && n >= 1 && n <= len(options)
	})
	n, _ := strconv.Atoi(value)
	return n, err
}

func (p setupPrompt) count(label string, target *int) error {
	value, err := p.ask(label, strconv.Itoa(*target), func(value string) bool {
		n, err := strconv.Atoi(value)
		return err == nil && n >= 0
	})
	if err == nil {
		*target, _ = strconv.Atoi(value)
	}
	return err
}

func runSetup(path string, input io.Reader, output io.Writer, project, explicit, selected string) (bool, error) {
	effective, err := applyConfigOverrides(defaultConfig(), project, explicit)
	if err != nil {
		return false, err
	}
	if selected == "" && !validAgent(effective.DefaultAgent) {
		_, err := lookupAgentExecutable(effective.DefaultAgent, effective)
		return false, err
	}
	p := setupPrompt{bufio.NewReader(input), output}
	fmt.Fprintln(output, "AutoDev first-run setup. Press Enter for the displayed default or Ctrl+C to cancel.")
	c, start, err := p.configure(project, explicit, selected)
	if errors.Is(err, errSetupCancelled) {
		fmt.Fprintln(output, "\nSetup cancelled.")
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := validateConfig(c); err != nil {
		return false, err
	}
	var data bytes.Buffer
	if err := toml.NewEncoder(&data).Encode(c); err != nil {
		return false, err
	}
	fmt.Fprintf(output, "\nSave user configuration to %s\n\n%s\n", path, data.String())
	save, err := p.choose("Confirm", 1, "Save", "Cancel")
	if errors.Is(err, errSetupCancelled) || err == nil && save == 2 {
		fmt.Fprintln(output, "\nSetup cancelled.")
		return false, nil
	}
	if err != nil {
		return false, err
	}

	err = saveSetupConfig(path, data.Bytes(), renameNewConfig)
	switch {
	case errors.Is(err, errSetupCancelled):
		fmt.Fprintln(output, "\nSetup cancelled.")
		return false, nil
	case errors.Is(err, os.ErrExist):
		fmt.Fprintln(output, "Another configuration already exists. Your selections were not saved.")
		return start, nil // The normal launch will reload the winning config.
	case err != nil:
		return false, fmt.Errorf("save %s: %w", path, err)
	}
	fmt.Fprintln(output, "Saved", path)
	return start, nil
}

func renameNewConfig(temp, path string) error {
	return unix.Renameat2(unix.AT_FDCWD, temp, unix.AT_FDCWD, path, unix.RENAME_NOREPLACE)
}

func saveSetupConfig(path string, data []byte, rename func(string, string) error) error {
	// Keep SIGINT at its default during prompts. During publication, allow
	// the writer to remove the temporary file and stop before launching.
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt)
	defer signal.Stop(interrupt)

	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	err := publishFile(path, data, func(temp, destination string) error {
		select {
		case <-interrupt:
			return errSetupCancelled
		default:
			return rename(temp, destination)
		}
	})
	// Stop synchronizes with signal delivery. An interrupt after rename
	// leaves the complete config in place and still cancels this launch.
	signal.Stop(interrupt)
	select {
	case <-interrupt:
		return errSetupCancelled
	default:
		return err
	}
}

func (p setupPrompt) configure(project, explicit, selected string) (Config, bool, error) {
	c := defaultConfig()
	start := true
	agents := []string{codexAgent, dshAgent}
	for {
		agent, err := p.choose("default_agent", slices.Index(agents, c.DefaultAgent)+1, "OpenAI Codex", "DeepSeek Harness")
		if err != nil {
			return c, false, err
		}
		c.DefaultAgent = agents[agent-1]
		effective, err := applyConfigOverrides(c, project, explicit)
		if err != nil {
			return c, false, err
		}
		launchAgent := effective.DefaultAgent
		if selected != "" {
			launchAgent = selected
		} else if !validAgent(launchAgent) {
			_, err := lookupAgentExecutable(launchAgent, effective)
			return c, false, err
		}
		defaultDependency, err := p.agentDependencies(&c, c.DefaultAgent)
		if err != nil {
			return c, false, err
		}
		launchDependency := defaultDependency
		if launchAgent != c.DefaultAgent {
			fmt.Fprintf(p.output, "This session uses %s. The saved default is %s.\n", launchAgent, c.DefaultAgent)
			launchDependency, err = p.agentDependencies(&c, launchAgent)
			if err != nil {
				return c, false, err
			}
		}
		if defaultDependency == nil && launchDependency == nil {
			break
		}
		options := []string{"Choose another default Agent", "Configure, save and exit"}
		if launchDependency == nil {
			options = append(options, "Configure and start this session anyway")
		}
		action, err := p.choose("Continue setup", 1, options...)
		if err != nil {
			return c, false, err
		}
		if action != 1 {
			start = action == 3
			break
		}
		c = defaultConfig()
	}

	fmt.Fprintln(p.output, "Worker and Reviewer limits are shared by all AutoDev sessions for this OS user. Project and invocation settings can further reduce them.")
	if err := p.count("max_workers", &c.Workers); err != nil {
		return c, false, err
	}
	if err := p.count("max_reviewers", &c.Reviewers); err != nil {
		return c, false, err
	}
	advanced, err := p.choose("Configure advanced options?", 2, "Yes", "No")
	if err != nil || advanced == 2 {
		return c, start, err
	}
	if err := p.count("max_review_retries", &c.Retries); err != nil {
		return c, false, err
	}
	if c.DefaultAgent == codexAgent {
		if err := p.count("max_subagents_per_worker", &c.Subagents); err != nil {
			return c, false, err
		}
		visualDefault := 2
		if c.Visual {
			visualDefault = 1
		}
		visual, err := p.choose("allow_visual_review", visualDefault, "Yes", "No")
		if err != nil {
			return c, false, err
		}
		c.Visual = visual == 1
		modes := []string{"temporary", "session", "disabled"}
		desktop, err := p.choose("desktop_control", slices.Index(modes, c.Desktop)+1, modes...)
		if err != nil {
			return c, false, err
		}
		c.Desktop = modes[desktop-1]
	}
	return c, start, nil
}

// offerPath reports the original check failure and lets the user retry with
// an absolute path (or retain the current value and continue despite it).
func (p setupPrompt) offerPath(label string, target *string) (bool, error) {
	value, err := p.ask(label+" (absolute path or Enter to skip)", "", func(value string) bool {
		return value == "" || filepath.IsAbs(value)
	})
	if err != nil || value == "" {
		return false, err
	}
	*target = value
	return true, nil
}

func (p setupPrompt) agentDependencies(c *Config, agent string) (dependency, promptErr error) {
	program := &c.Agents.Codex.Executable
	if agent == dshAgent {
		fmt.Fprintln(p.output, "DeepSeek requires both official DeepSeek Harness (DSH) and the separate DeepSeek Harness TUI project.")
		fmt.Fprintf(p.output, "Install DSH %s and TUI %s, use Node.js 24+ on PATH, and sign in through DSH. Headless roles require Linux x86-64, Landlock ABI 6+, libseccomp and /usr/bin/python3. See the AutoDev README for setup.\n", dshVersion, dshTUIVersion)
		program = &c.Agents.DeepSeek.Executable
	}
	var executable string
	for {
		var err error
		executable, err = lookupAgentExecutable(agent, *c)
		if err == nil && agent == dshAgent {
			executable, err = canonical(executable)
			if err == nil {
				err = checkDSHProxyPaths("", executable)
			}
		}
		if err == nil {
			err = probeAgentVersion(agent, executable)
		}
		if err == nil {
			break
		}
		fmt.Fprintln(p.output, err)
		retry, promptErr := p.offerPath("Agent executable", program)
		if promptErr != nil || !retry {
			return err, promptErr
		}
	}
	if agent != dshAgent {
		return nil, nil
	}
	for {
		modules, err := nativeDSHModules(executable, *c)
		if err == nil {
			err = checkDSHProxyPaths("", modules)
		}
		if err == nil {
			err = checkDSHProxyModules(modules)
		}
		if err == nil {
			break
		}
		fmt.Fprintln(p.output, err)
		retry, promptErr := p.offerPath("DeepSeek TUI node_modules", &c.Agents.DeepSeek.TUIModules)
		if promptErr != nil || !retry {
			return err, promptErr
		}
	}
	for {
		if _, err := dshCredentials(*c); err != nil {
			fmt.Fprintln(p.output, err)
			retry, promptErr := p.offerPath("Native login store", &c.Agents.DeepSeek.Credentials)
			if promptErr != nil || !retry {
				return err, promptErr
			}
		} else {
			break
		}
	}
	if err := checkDSHHeadlessHost(executable); err != nil {
		fmt.Fprintln(p.output, err)
		return err, nil
	}
	return nil, nil
}

func checkDSHHeadlessHost(executable string) error {
	if runtime.GOARCH != "amd64" {
		return errors.New("DSH headless tool confinement requires Linux x86-64")
	}
	if _, _, err := dshHeadlessInstall(executable); err != nil {
		return err
	}
	if _, err := dshHeadlessNode(); err != nil {
		return err
	}
	script, err := dshHeadlessAssets.ReadFile("dsh_headless_assets/isolate.py")
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/python3", "-I", "-c", string(script), "--check-host").CombinedOutput()
	if err != nil {
		return fmt.Errorf("DSH Headless Python, Landlock and libseccomp check: %w %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

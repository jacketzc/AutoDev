package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type dshBinding struct {
	Generation, NativeID, Tree string
}

type dshAdmission struct {
	Digest, Generation, NativeID, Tree string
	Args                               []string
	Expires                            int64
	Unattended                         bool
}

func readDSHBinding(dir, generation string) (dshBinding, error) {
	var binding dshBinding
	err := readJSON(filepath.Join(dir, "dsh-proxy", "binding.json"), &binding)
	if err != nil {
		return binding, err
	}
	tree, err := canonical(integration(dir))
	if err != nil {
		return binding, err
	}
	if generation == "" || binding.Generation != generation || !threadID.MatchString(binding.NativeID) || binding.Tree != tree {
		return binding, errors.New("DeepSeek Proxy binding does not match this launch")
	}
	return binding, nil
}

// The native binding can reach disk just before the Proxy owner exits. Adopt
// that exact ID on the next launch while holding the Proxy lease.
func recoverDSHBinding(dir string, s Session, replacing bool) (Session, error) {
	path := filepath.Join(dir, "dsh-proxy", "binding.json")
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return s, nil
	} else if err != nil {
		return s, err
	}
	var previous proxyProcess
	if err := readJSON(filepath.Join(dir, "proxy.json"), &previous); err != nil {
		if s.Proxy != "" || replacing {
			return s, nil
		}
		return s, fmt.Errorf("cannot verify prior DeepSeek binding; use resume --recover to replace it: %w", err)
	}
	binding, err := readDSHBinding(dir, previous.Token)
	if err != nil {
		// A later launch may have failed before publishing its own binding.
		// The already recorded exact ID remains authoritative in that case.
		if s.Proxy != "" || replacing {
			return s, nil
		}
		return s, fmt.Errorf("cannot verify prior DeepSeek binding; use resume --recover to replace it: %w", err)
	}
	return recordProxyID(dir, binding.NativeID)
}

func runDSHProxy(dir string, s Session, c Config, bin, executable, instructions string, control proxyProcess, lease *os.File, recoverMode bool) error {
	modules, err := nativeDSHModules(executable, c)
	if err != nil {
		return err
	}
	credentials, err := dshCredentials(c)
	if err != nil {
		return err
	}
	if err := protectDSHProxyState(dir, s); err != nil {
		return err
	}
	expected := s.Proxy
	if recoverMode {
		expected = ""
	}
	if expected != "" && !threadID.MatchString(expected) {
		return errors.New("invalid saved DeepSeek Session ID; use resume --recover")
	}
	tree := integration(dir)
	cmd, err := prepareDSHProxy(dir, tree, s.ID, expected, control.Token, instructions, bin, executable, modules, credentials, dshModelRoute(c))
	if err != nil {
		return err
	}
	cmd.Dir = tree
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.ExtraFiles = append(cmd.ExtraFiles, lease)
	if err := cmd.Start(); err != nil {
		return err
	}
	control.Child, err = identity(cmd.Process.Pid)
	if err == nil {
		err = writeJSON(filepath.Join(dir, "proxy.json"), control)
	}
	if err != nil {
		interruptChild(cmd)
		_ = cmd.Wait()
		return err
	}

	save := func() error {
		binding, err := readDSHBinding(dir, control.Token)
		if err != nil {
			return err
		}
		if expected != "" && expected != binding.NativeID {
			return errors.New("DeepSeek resumed an unexpected Session")
		}
		_, err = recordProxyID(dir, binding.NativeID)
		return err
	}
	wait := make(chan error, 1)
	go func() { wait <- cmd.Wait() }()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	saved := false
	for {
		select {
		case err := <-wait:
			if !saved {
				err = errors.Join(err, save())
			}
			if err != nil {
				return fmt.Errorf("DeepSeek Proxy exit or Session binding: %w", err)
			}
			fmt.Fprintf(os.Stderr, "\nTo continue with AutoDev, run:\n  autodev resume %s\n", s.ID)
			return nil
		case <-tick.C:
			if !saved {
				saved = save() == nil
			}
		}
	}
}

func protectDSHProxyState(dir string, s Session) error {
	if s.Project.Common == "" {
		return protectDSHState(dir)
	}
	return protectDSHState(dir, s.Project.Common)
}

// DSH's Linux workspace-write policy grants the host temp directory to shell
// tools. Managed state and Git metadata must be outside that write grant.
func protectDSHState(paths ...string) error {
	for _, path := range paths {
		resolved, err := canonical(path)
		if err != nil {
			return err
		}
		if resolved == "/tmp" || strings.HasPrefix(resolved, "/tmp/") {
			return errors.New("DeepSeek managed state and Git metadata must be outside /tmp, which native workspace-write grants to tools")
		}
	}
	return nil
}

func dispatchDSH(args []string) error {
	if !supportsDSH {
		return errDSHUnsupported
	}
	const denied = "DeepSeek managed invocation requires a current, one-time native Proxy admission"
	if len(args) < 4 || !threadID.MatchString(args[2]) {
		return errors.New(denied)
	}
	id, generation, nativeID := args[0], args[1], args[2]
	command := args[3:]
	switch command[0] {
	case "clean":
		if len(command) != 1 && !slices.Equal(command, []string{"clean", "--apply"}) {
			return errors.New("use clean [--apply] for the bound session")
		}
	case "forceclean":
		if len(command) != 1 {
			return errors.New("use forceclean for the bound session")
		}
	case "repo", "agent", "git", "preview", "session":
		if len(command) < 2 {
			return errors.New("specify a managed operation")
		}
	default:
		return errors.New("operation is unavailable from the DeepSeek Proxy")
	}
	if command[0] == "agent" && (command[1] == "start" || command[1] == "resume") {
		for _, arg := range command[2:] {
			if arg == "--file" || strings.HasPrefix(arg, "--file=") || arg == "-file" || strings.HasPrefix(arg, "-file=") {
				return errors.New("DeepSeek managed agent requests require an inline --prompt")
			}
		}
	}
	dir, s, err := sessionID(id)
	if err != nil || s.Agent != dshAgent {
		return errors.New(denied)
	}
	if err := protectDSHProxyState(dir, s); err != nil {
		return err
	}
	var proof struct{ Ticket, Nonce string }
	in := json.NewDecoder(io.LimitReader(os.Stdin, 4096))
	if in.Decode(&proof) != nil || !hexIdentity(proof.Ticket, 48) || !hexIdentity(proof.Nonce, 64) {
		return errors.New(denied)
	}
	// Rename is an atomic claim. Only the winning invocation reads the ticket.
	base := filepath.Join(dir, "dsh-proxy", "admissions", proof.Ticket)
	claimed := base + "." + newID()
	if err := os.Rename(base+".json", claimed); err != nil {
		return errors.New(denied)
	}
	defer os.Remove(claimed)
	var ticket dshAdmission
	digest := sha256.Sum256([]byte(proof.Nonce))
	if readJSON(claimed, &ticket) != nil || ticket.Digest != hex.EncodeToString(digest[:]) ||
		ticket.Generation != generation || ticket.NativeID != nativeID ||
		ticket.Expires <= time.Now().UnixMilli() || !slices.Equal(ticket.Args, command) {
		return errors.New(denied)
	}
	binding, err := readDSHBinding(dir, generation)
	if err != nil || binding.NativeID != nativeID || binding.Tree != ticket.Tree {
		return errors.New(denied)
	}
	cwd, err := canonical(".")
	if err != nil || cwd != binding.Tree {
		return errors.New(denied)
	}
	var control proxyProcess
	if readJSON(filepath.Join(dir, "proxy.json"), &control) != nil || control.Token != generation ||
		!control.Owner.alive() || !control.Child.alive() || proxyStatus(dir) != "active" {
		return errors.New(denied)
	}
	if err := verifyProxyDir(dir, s); err != nil {
		return err
	}
	if ticket.Unattended {
		if command[0] == "forceclean" || len(command) < 2 {
			return errors.New("no unattended admission for this operation. Use /permission workspace-write")
		}
		// Full access removes the native prompt. Keep a durable receipt without
		// copying prompts or preview command secrets into the session notes.
		data, _ := json.Marshal(command)
		if err := note(dir, Note{Kind: "unattended_admission",
			Text: fmt.Sprintf("%s danger-full-access %s sha256=%x", generation, strings.Join(command[:2], " "), sha256.Sum256(data))}); err != nil {
			return err
		}
	}
	switch command[0] {
	case "clean":
		return clean(dir, s, len(command) == 2, false)
	case "forceclean":
		return clean(dir, s, true, true)
	default:
		return managedCommand(dir, s, command, ticket.Unattended)
	}
}

func hexIdentity(value string, length int) bool {
	if len(value) != length {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

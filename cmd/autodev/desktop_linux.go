package main

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// Never switch sessions or unlock. Require a local, active graphical logind
// session owned by this uid. Missing lock-state evidence fails closed.
func desktopAvailable() bool {
	id := os.Getenv("XDG_SESSION_ID")
	if !identifier.MatchString(id) || os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/loginctl", "show-session", id, "-p", "Active", "-p", "Remote", "-p", "LockedHint", "-p", "User", "-p", "Type").Output()
	if err != nil {
		return false
	}
	props := map[string]string{}
	for _, line := range strings.Split(string(out), "\n") {
		k, v, _ := strings.Cut(line, "=")
		props[k] = v
	}
	return props["User"] == strconv.Itoa(os.Getuid()) && props["Active"] == "yes" && props["Remote"] == "no" && props["LockedHint"] == "no" && (props["Type"] == "x11" || props["Type"] == "wayland")
}

func managedPID(cmd *exec.Cmd, _ managed) int { return cmd.Process.Pid }

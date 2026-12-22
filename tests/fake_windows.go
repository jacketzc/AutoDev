// Windows doesn't use shebangs. Forward the original argv and standard streams
// to the same Python fixture used on Linux.
package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

func main() {
	script := os.Getenv("AUTODEV_TEST_SCRIPT")
	if filepath.Base(os.Args[0]) == "ssh.exe" || filepath.Base(os.Args[0]) == "ssh" {
		// Keep the simulated stall in ssh.exe itself. A sleeping Python child
		// would retain the caller's pipes after CommandContext kills ssh.exe.
		if len(os.Args) > 3 {
			if _, err := os.Stat(filepath.Join(os.Getenv("TEST_PEERS"), os.Args[3], "slow")); err == nil {
				time.Sleep(8 * time.Second)
				os.Exit(255)
			}
		}
		script = filepath.Join(filepath.Dir(script), "fake-ssh.py")
	}
	cmd := exec.Command(os.Getenv("AUTODEV_TEST_PYTHON"), append([]string{script}, os.Args[1:]...)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		if cmd.ProcessState != nil {
			os.Exit(cmd.ProcessState.ExitCode())
		}
		panic(err)
	}
}

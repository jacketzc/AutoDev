// Windows doesn't use shebangs. Forward the original argv and standard streams
// to the same Python fixture used on Linux.
package main

import (
	"os"
	"os/exec"
	"path/filepath"
)

func main() {
	script := os.Getenv("AUTODEV_TEST_SCRIPT")
	if filepath.Base(os.Args[0]) == "ssh.exe" || filepath.Base(os.Args[0]) == "ssh" {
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

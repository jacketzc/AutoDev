package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"regexp"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

const codexContinueHeader = "To continue this session, run:\n"

var terminalColor = regexp.MustCompile("\x1b\\[[0-9;]*m")

type codexOutput struct {
	destination io.Writer
	thread      string
	pending     []byte
}

func (out *codexOutput) Write(data []byte) (int, error) {
	out.pending = append(out.pending, data...)
	header := []byte(codexContinueHeader)
	keep := 0
	if start := bytes.LastIndex(out.pending, header); start >= 0 &&
		len(out.pending)-start <= 4096 && out.mayBeFooter(out.pending[start:]) {
		keep = len(out.pending) - start
	} else {
		// A terminal write can split the footer header at any byte.
		for keep = min(len(header)-1, len(out.pending)); keep > 0; keep-- {
			if bytes.HasSuffix(out.pending, header[:keep]) {
				break
			}
		}
	}
	emit := len(out.pending) - keep
	if _, err := out.destination.Write(out.pending[:emit]); err != nil {
		return 0, err
	}
	out.pending = append(out.pending[:0], out.pending[emit:]...)
	return len(data), nil
}

func (out *codexOutput) mayBeFooter(data []byte) bool {
	plain := terminalColor.ReplaceAllString(string(data), "")
	// A color escape may itself be split across writes.
	if escape := strings.LastIndexByte(plain, '\x1b'); escape >= 0 {
		plain = plain[:escape]
	}
	footer := codexContinueHeader + "  codex resume " + out.thread + "\n"
	rest, found := strings.CutPrefix(plain, footer)
	return strings.HasPrefix(footer, plain) || (found && strings.Count(rest, "\n") <= 1)
}

func (out *codexOutput) finish() {
	plain := terminalColor.ReplaceAllString(string(out.pending), "")
	footer := codexContinueHeader + "  codex resume " + out.thread + "\n"
	if rest, found := strings.CutPrefix(plain, footer); found {
		picker, valid := strings.CutPrefix(rest, "Or run codex resume and select ")
		if rest == "" || (valid && strings.HasSuffix(picker, ".\n") && strings.Count(picker, "\n") == 1) {
			return
		}
	}
	out.destination.Write(out.pending)
}

func attachCodexOutput(cmd *exec.Cmd, output *codexOutput) (start, finish func()) {
	terminal := int(os.Stdout.Fd())
	size, err := unix.IoctlGetWinsize(terminal, unix.TIOCGWINSZ)
	if err != nil {
		cmd.Stdout = output
		return func() {}, sync.OnceFunc(output.finish)
	}
	master, slave, err := openOutputPTY(size)
	if err != nil {
		// Codex still needs a real terminal if a PTY cannot be allocated.
		return func() {}, func() {}
	}
	cmd.Stdout = slave
	masterConn, _ := master.SyscallConn()
	resize := make(chan os.Signal, 1)
	done := make(chan struct{})
	var copied chan struct{}
	start = func() {
		slave.Close()
		signal.Notify(resize, unix.SIGWINCH)
		go func() {
			for {
				select {
				case <-resize:
					if size, err := unix.IoctlGetWinsize(terminal, unix.TIOCGWINSZ); err == nil {
						masterConn.Control(func(fd uintptr) {
							unix.IoctlSetWinsize(int(fd), unix.TIOCSWINSZ, size)
						})
					}
				case <-done:
					return
				}
			}
		}()
		copied = make(chan struct{})
		go func() {
			defer close(copied)
			io.Copy(output, master)
		}()
	}
	finish = sync.OnceFunc(func() {
		if copied != nil {
			signal.Stop(resize)
			close(done)
			// Allow trailing output to drain even if a descendant inherited stdout.
			master.SetReadDeadline(time.Now().Add(250 * time.Millisecond))
			<-copied
		}
		slave.Close()
		master.Close()
		output.finish()
	})
	return start, finish
}

func openOutputPTY(size *unix.Winsize) (master, slave *os.File, err error) {
	master, err = os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	// Keep the original terminal for input, so Codex still owns its input modes.
	// Disable output processing on the extra PTY to avoid converting bytes twice.
	slave, err = setupOutputPTY(int(master.Fd()), size)
	if err != nil {
		master.Close()
		return nil, nil, err
	}
	return master, slave, nil
}

func setupOutputPTY(master int, size *unix.Winsize) (*os.File, error) {
	if err := unix.IoctlSetPointerInt(master, unix.TIOCSPTLCK, 0); err != nil {
		return nil, err
	}
	number, err := unix.IoctlGetInt(master, unix.TIOCGPTN)
	if err != nil {
		return nil, err
	}
	slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		return nil, err
	}
	termios, err := unix.IoctlGetTermios(int(slave.Fd()), unix.TCGETS)
	if err == nil {
		termios.Oflag &^= unix.OPOST
		err = unix.IoctlSetTermios(int(slave.Fd()), unix.TCSETS, termios)
	}
	if err == nil {
		err = unix.IoctlSetWinsize(int(slave.Fd()), unix.TIOCSWINSZ, size)
	}
	if err != nil {
		slave.Close()
		return nil, err
	}
	return slave, nil
}

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

type procInfo struct {
	Start   uint64
	Session int
	State   string
}

func proc(pid int) (procInfo, error) {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return procInfo{}, err
	}
	end := strings.LastIndexByte(string(data), ')')
	if end < 0 {
		return procInfo{}, errors.New("invalid process stat")
	}
	fields := strings.Fields(string(data[end+1:]))
	if len(fields) < 20 {
		return procInfo{}, errors.New("short process stat")
	}
	start, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil {
		return procInfo{}, err
	}
	sid, err := strconv.Atoi(fields[3])
	return procInfo{start, sid, fields[0]}, err
}

func bootID() string {
	id, _ := os.ReadFile("/proc/sys/kernel/random/boot_id")
	return strings.TrimSpace(string(id))
}

func identity(pid int) (process, error) {
	p, err := proc(pid)
	if err != nil {
		return process{}, err
	}
	boot := bootID()
	if boot == "" {
		return process{}, errors.New("boot identity unavailable")
	}
	return process{pid, p.Start, boot}, nil
}

func (p process) alive() bool {
	current, err := proc(p.PID)
	return p.PID > 0 && p.Boot != "" && bootID() == p.Boot && err == nil && current.State != "Z" && current.Start == p.Start
}

func (p process) send(sig unix.Signal) error {
	if !p.alive() {
		return os.ErrProcessDone
	}
	fd, err := unix.PidfdOpen(p.PID, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	if !p.alive() {
		return os.ErrProcessDone
	}
	return unix.PidfdSendSignal(fd, sig, nil, 0)
}

func runtimeDir() (string, error) {
	// One lock namespace per OS user, even with different XDG data directories.
	path := filepath.Join("/tmp", fmt.Sprintf("autodev-runtime-%d", os.Getuid()))
	if err := os.Mkdir(path, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return "", err
	}
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		return "", err
	}
	if st.Uid != uint32(os.Getuid()) || st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Mode&0777 != 0700 {
		return "", fmt.Errorf("%s is not a private directory owned by the current user", path)
	}
	return path, nil
}

// The runner owns a Linux session. Commands that intentionally daemonize into a
// different session are outside its lifetime; managed commands stay foreground.
func members(sid int) []process {
	entries, _ := os.ReadDir("/proc")
	var result []process
	boot := bootID()
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid == os.Getpid() {
			continue
		}
		current, err := proc(pid)
		if err == nil && current.Session == sid && current.State != "Z" {
			result = append(result, process{pid, current.Start, boot})
		}
	}
	return result
}

func runnerFiles(arg string) ([]*os.File, error) {
	nfiles, err := strconv.Atoi(arg)
	if err != nil {
		return nil, err
	}
	if nfiles < 1 || nfiles > 6 {
		return nil, errors.New("invalid runner lease descriptors")
	}
	var files []*os.File
	for i := 0; i < nfiles; i++ {
		f := os.NewFile(uintptr(3+i), "lease")
		files = append(files, f)
	}
	return files, nil
}

func checkRunner(p process) error {
	if info, err := proc(p.PID); err != nil || info.Session != p.PID {
		return errors.New("runner lacks its own process session")
	}
	return nil
}

type managed struct {
	pid      int
	signaled map[process]unix.Signal
}

func (managed) close() {}
func (managed) wait(cmd *exec.Cmd) (int, error) {
	err := cmd.Wait()
	return cmd.ProcessState.ExitCode(), err
}

func startManaged(cmd *exec.Cmd, files []*os.File, p process) (managed, error) {
	cmd.ExtraFiles = files
	return managed{p.PID, make(map[process]unix.Signal)}, cmd.Start()
}

func (m managed) drain(since time.Time) bool {
	live := members(m.pid)
	sig := unix.SIGINT
	if time.Since(since) > 2*time.Second {
		sig = unix.SIGTERM
	}
	if time.Since(since) > 4*time.Second {
		sig = unix.SIGKILL
	}
	for _, child := range live {
		if m.signaled[child] != sig && child.send(sig) == nil {
			m.signaled[child] = sig
		}
	}
	return len(live) == 0
}

func startLeased(cmd *exec.Cmd, files []*os.File, mode leaseMode) error {
	cmd.ExtraFiles = files
	if mode != leaseOnly {
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	}
	return cmd.Start()
}

func (p process) wake() error       { return p.send(unix.SIGUSR1) }
func (p process) interrupt() error  { return p.send(unix.SIGINT) }
func interruptChild(cmd *exec.Cmd)  { cmd.Process.Signal(unix.SIGINT) }
func notifyRunner(c chan os.Signal) { signal.Notify(c, unix.SIGUSR1, unix.SIGTERM, unix.SIGINT) }
func terminal(f *os.File) bool {
	_, err := unix.IoctlGetTermios(int(f.Fd()), unix.TCGETS)
	return err == nil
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

const supportsDSH = true

var agentPath = exec.LookPath

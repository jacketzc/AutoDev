package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const supportsDSH = false

func dshProxyPrivateDir(string) error { return errDSHUnsupported }

func terminal(f *os.File) bool {
	var mode uint32
	return windows.GetConsoleMode(windows.Handle(f.Fd()), &mode) == nil
}

// npm's .cmd and .ps1 shims use a shell. Locate the bundled official
// executable instead, keeping every argument (including prompts) out of cmd.
func agentPath(name string) (string, error) {
	path, err := exec.LookPath(name)
	if err != nil {
		return "", err
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".exe":
		return path, nil
	case ".cmd", ".bat", ".ps1":
		root := filepath.Join(filepath.Dir(path), "node_modules", "@openai")
		if filepath.Base(filepath.Dir(path)) == ".bin" {
			root = filepath.Join(filepath.Dir(path), "..", "@openai")
		}
		for _, pkg := range []string{filepath.Join("codex", "node_modules", "@openai", "codex-win32-x64"), "codex-win32-x64", "codex"} {
			for _, dir := range []string{"bin", "codex"} {
				exe := filepath.Join(root, pkg, "vendor", "x86_64-pc-windows-msvc", dir, "codex.exe")
				if p, err := exec.LookPath(exe); err == nil {
					return p, nil
				}
			}
		}
	}
	return "", fmt.Errorf("cannot resolve %s to native Codex; configure the absolute path to codex.exe", path)
}

func created(h windows.Handle) (uint64, error) {
	var start, end, kernel, user windows.Filetime
	err := windows.GetProcessTimes(h, &start, &end, &kernel, &user)
	return uint64(start.HighDateTime)<<32 | uint64(start.LowDateTime), err
}

func identity(pid int) (process, error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return process{}, err
	}
	defer windows.CloseHandle(h)
	t, err := created(h)
	return process{pid, t, "windows"}, err
}

// Check and act on the same kernel object, never re-open a checked PID.
func (p process) verified(access uint32) (windows.Handle, error) {
	if p.PID <= 0 || p.Start == 0 || p.Boot != "windows" {
		return 0, os.ErrProcessDone
	}
	h, err := windows.OpenProcess(access|windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, uint32(p.PID))
	if err == windows.ERROR_INVALID_PARAMETER {
		return 0, os.ErrProcessDone
	}
	if err != nil {
		return 0, err
	}
	t, err := created(h)
	if err == nil && t == p.Start {
		var state uint32
		state, err = windows.WaitForSingleObject(h, 0)
		if err == nil && state == uint32(windows.WAIT_TIMEOUT) {
			return h, nil
		}
	}
	windows.CloseHandle(h)
	if err != nil {
		return 0, err
	}
	return 0, os.ErrProcessDone
}

func (p process) alive() bool {
	h, err := p.verified(0)
	if err != nil {
		return false
	}
	windows.CloseHandle(h)
	return true
}

func (p process) interrupt() error {
	h, err := p.verified(windows.PROCESS_TERMINATE)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	// CTRL_C_EVENT cannot be scoped to a group. Never broadcast to group 0.
	if windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, uint32(p.PID)) == nil {
		state, err := windows.WaitForSingleObject(h, 2000)
		if err != nil {
			return err
		}
		if state == windows.WAIT_OBJECT_0 {
			return nil
		}
	}
	return windows.TerminateProcess(h, 1)
}

func interruptChild(cmd *exec.Cmd) {
	if p, err := identity(cmd.Process.Pid); err == nil && p.interrupt() == nil {
		return
	}
	cmd.Process.Kill()
}

func (p process) wake() error       { return nil } // Runner polls stop.json every 250 ms.
func notifyRunner(c chan os.Signal) { signal.Notify(c, os.Interrupt) }
func checkRunner(process) error     { return nil }

func startLeased(cmd *exec.Cmd, files []*os.File, mode leaseMode, extra ...windows.Handle) error {
	attr := &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP}
	var handles []string
	for _, f := range files {
		extra = append(extra, windows.Handle(f.Fd()))
	}
	for _, src := range extra {
		duplicate, err := inherit(src)
		if err != nil {
			return err
		}
		defer windows.CloseHandle(duplicate)
		attr.AdditionalInheritedHandles = append(attr.AdditionalInheritedHandles, syscall.Handle(duplicate))
		handles = append(handles, strconv.FormatUint(uint64(duplicate), 10))
	}
	if mode != leaseOnly {
		// Give background commands a shared, invisible console. A detached
		// Runner has no console to inherit, so each Git or shell invocation
		// can allocate a new terminal window.
		attr.CreationFlags |= windows.CREATE_NO_WINDOW
		cmd.Args[len(cmd.Args)-1] = strings.Join(handles, ",")
	}
	// Console isolation does not detach a process from the receiver's SSH
	// job, which can close as soon as submit/reply returns. Never retry attached
	// or apply breakaway to local launches or the _drain lease guard.
	if mode == receiverRunner {
		attr.CreationFlags |= windows.CREATE_BREAKAWAY_FROM_JOB
	}
	cmd.SysProcAttr = attr
	err := cmd.Start()
	if mode == receiverRunner && errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return errors.New("Windows denied receiver Runner startup with CREATE_BREAKAWAY_FROM_JOB (access denied); check SSH job policy")
	}
	return err
}

func runnerFiles(arg string) ([]*os.File, error) {
	var files []*os.File
	for _, value := range strings.Split(arg, ",") {
		n, err := strconv.ParseUint(value, 10, 64)
		if err != nil || n == 0 || len(files) >= 6 {
			return nil, errors.New("invalid runner lease handle")
		}
		h := windows.Handle(n)
		if err := windows.SetHandleInformation(h, windows.HANDLE_FLAG_INHERIT, 0); err != nil {
			return nil, err
		}
		f, err := checkedFile(h, "lease", false)
		if err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	return files, nil
}

func inherit(src windows.Handle) (windows.Handle, error) {
	var duplicate windows.Handle
	err := windows.DuplicateHandle(windows.CurrentProcess(), src, windows.CurrentProcess(), &duplicate, 0, true, windows.DUPLICATE_SAME_ACCESS)
	return duplicate, err
}

type managed struct {
	job, child windows.Handle
	input      <-chan error
}

func (m managed) close() {
	windows.CloseHandle(m.child)
	windows.CloseHandle(m.job)
}

func (m managed) wait(_ *exec.Cmd) (int, error) {
	if _, err := windows.WaitForSingleObject(m.child, windows.INFINITE); err != nil {
		return -1, err
	}
	var code uint32
	if err := windows.GetExitCodeProcess(m.child, &code); err != nil {
		return -1, err
	}
	// A descendant may still have the read end of stdin.
	for !m.drain(time.Time{}) {
		time.Sleep(15 * time.Millisecond)
	}
	inputErr := <-m.input
	if code != 0 {
		return int(code), fmt.Errorf("exit status %d", code)
	}
	if errors.Is(inputErr, windows.ERROR_BROKEN_PIPE) || errors.Is(inputErr, windows.ERROR_NO_DATA) {
		inputErr = nil
	}
	return 0, inputErr
}

func (m managed) drain(_ time.Time) bool {
	var info struct {
		Times                                 [4]int64
		PageFaults, Total, Active, Terminated uint32
	}
	if windows.QueryInformationJobObject(m.job, windows.JobObjectBasicAccountingInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), nil) == nil && info.Active == 0 {
		return true
	}
	windows.TerminateJobObject(m.job, 1)
	return false
}

// A runner's handles can close in any order on a crash. This per-run copy
// holds the same lease objects until the runner exits AND the job is empty.
// Only inherited kernel handles are used. No PID lookup, polling of state
// files or long-lived service is involved.
func init() {
	if len(os.Args) != 3 || os.Args[1] != "_drain" {
		return
	}
	fields := strings.SplitN(os.Args[2], ",", 3)
	if len(fields) != 3 {
		os.Exit(1)
	}
	parent, e1 := strconv.ParseUint(fields[0], 10, 64)
	job, e2 := strconv.ParseUint(fields[1], 10, 64)
	if e1 != nil || e2 != nil {
		os.Exit(1)
	}
	if _, err := windows.WaitForSingleObject(windows.Handle(parent), windows.INFINITE); err != nil {
		os.Exit(1)
	}
	m := managed{job: windows.Handle(job)}
	for !m.drain(time.Time{}) {
		time.Sleep(15 * time.Millisecond)
	}
	os.Exit(0)
}

func holdLeases(job windows.Handle, files []*os.File) error {
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	parent, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(os.Getpid()))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(parent)
	guard := exec.Command(bin, "_drain", "")
	if err := startLeased(guard, files, detachedProcess, parent, job); err != nil {
		return err
	}
	return guard.Process.Release()
}

func startManaged(cmd *exec.Cmd, files []*os.File, _ process) (managed, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return managed{}, err
	}
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	_, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits)))
	if err == nil && len(files) != 0 {
		err = holdLeases(job, files)
	}
	if err == nil {
		var m managed
		m, err = createInJob(cmd, job)
		if err == nil {
			return m, nil
		}
	}
	windows.CloseHandle(job)
	return managed{}, err
}

// Go 1.23 SysProcAttr cannot supply PROC_THREAD_ATTRIBUTE_JOB_LIST.
// Let CreateProcess assign the job atomically, before any child can run.
func createInJob(cmd *exec.Cmd, job windows.Handle) (result managed, err error) {
	const jobList = 0x0002000d
	if cmd.Err != nil {
		return managed{}, cmd.Err
	}
	if cmd.Env != nil {
		return managed{}, errors.New("managed child must inherit the runner environment")
	}
	path, err := windows.UTF16PtrFromString(cmd.Path)
	if err != nil {
		return managed{}, err
	}
	args, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(cmd.Args))
	if err != nil {
		return managed{}, err
	}
	var dir *uint16
	if cmd.Dir != "" {
		dir, err = windows.UTF16PtrFromString(cmd.Dir)
		if err != nil {
			return managed{}, err
		}
	}
	attrs, err := windows.NewProcThreadAttributeList(2)
	if err != nil {
		return managed{}, err
	}
	defer attrs.Delete()
	if err := attrs.Update(jobList, unsafe.Pointer(&job), unsafe.Sizeof(job)); err != nil {
		return managed{}, err
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		return managed{}, err
	}
	defer reader.Close()
	defer func() {
		if err != nil {
			writer.Close()
		}
	}()
	var si windows.StartupInfoEx
	si.Cb = uint32(unsafe.Sizeof(si))
	si.ProcThreadAttributeList = attrs.List()
	si.Flags = windows.STARTF_USESTDHANDLES
	stdout, _ := cmd.Stdout.(*os.File)
	stderr, _ := cmd.Stderr.(*os.File)
	var handles [3]windows.Handle
	for i, f := range []*os.File{reader, stdout, stderr} {
		if f == nil {
			f, err = os.OpenFile(os.DevNull, os.O_WRONLY, 0)
			if err != nil {
				return managed{}, err
			}
			defer f.Close()
		}
		handles[i], err = inherit(windows.Handle(f.Fd()))
		if err != nil {
			return managed{}, err
		}
		defer windows.CloseHandle(handles[i])
	}
	si.StdInput, si.StdOutput, si.StdErr = handles[0], handles[1], handles[2]
	if err := attrs.Update(windows.PROC_THREAD_ATTRIBUTE_HANDLE_LIST, unsafe.Pointer(&handles[0]), unsafe.Sizeof(handles)); err != nil {
		return managed{}, err
	}
	var pi windows.ProcessInformation
	if err := windows.CreateProcess(path, args, nil, nil, true, windows.EXTENDED_STARTUPINFO_PRESENT, nil, dir, &si.StartupInfo, &pi); err != nil {
		return managed{}, err
	}
	windows.CloseHandle(pi.Thread)
	done := make(chan error, 1)
	go func() {
		var err error
		if cmd.Stdin != nil {
			_, err = io.Copy(writer, cmd.Stdin)
		}
		writer.Close()
		done <- err
	}()
	return managed{job, pi.Process, done}, nil
}

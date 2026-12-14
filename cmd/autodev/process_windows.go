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
	return windows.TerminateProcess(h, 1)
}

func interruptChild(cmd *exec.Cmd)  { cmd.Process.Kill() }
func (p process) wake() error       { return nil } // Runner polls stop.json every 250 ms.
func notifyRunner(c chan os.Signal) { signal.Notify(c, os.Interrupt) }
func checkRunner(process) error     { return nil }

func startLeased(cmd *exec.Cmd, files []*os.File, runner bool) error {
	attr := &syscall.SysProcAttr{}
	var handles []string
	for _, f := range files {
		var duplicate windows.Handle
		err := windows.DuplicateHandle(windows.CurrentProcess(), windows.Handle(f.Fd()), windows.CurrentProcess(), &duplicate, 0, true, windows.DUPLICATE_SAME_ACCESS)
		if err != nil {
			return err
		}
		defer windows.CloseHandle(duplicate)
		attr.AdditionalInheritedHandles = append(attr.AdditionalInheritedHandles, syscall.Handle(duplicate))
		handles = append(handles, strconv.FormatUint(uint64(duplicate), 10))
	}
	if runner {
		attr.CreationFlags = windows.CREATE_NEW_PROCESS_GROUP | windows.DETACHED_PROCESS
		cmd.Args[len(cmd.Args)-1] = strings.Join(handles, ",")
	}
	cmd.SysProcAttr = attr
	return cmd.Start()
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

type managed windows.Handle

func (m managed) close() { windows.CloseHandle(windows.Handle(m)) }
func (m managed) drain(_ time.Time) bool {
	// Keep the leases until the last descendant has actually exited.
	job := windows.Handle(m)
	var info struct {
		Times                                 [4]int64
		PageFaults, Total, Active, Terminated uint32
	}
	if windows.QueryInformationJobObject(job, windows.JobObjectBasicAccountingInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), nil) == nil && info.Active == 0 {
		return true
	}
	windows.TerminateJobObject(job, 1)
	return false
}

func startManaged(cmd *exec.Cmd, _ []*os.File, _ process) (managed, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, err
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	_, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)))
	if err == nil {
		// No user code can spawn a descendant before assignment succeeds.
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_SUSPENDED}
		if err = cmd.Start(); err == nil {
			if err = attach(job, uint32(cmd.Process.Pid)); err == nil {
				return managed(job), nil
			}
			cmd.Process.Kill()
			cmd.Wait()
		}
	}
	windows.CloseHandle(job)
	return 0, err
}

func attach(job windows.Handle, pid uint32) error {
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, pid)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	if err := windows.AssignProcessToJobObject(job, h); err != nil {
		return err
	}
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(snapshot)
	var entry windows.ThreadEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	for err = windows.Thread32First(snapshot, &entry); err == nil; err = windows.Thread32Next(snapshot, &entry) {
		if entry.OwnerProcessID != pid {
			continue
		}
		thread, err := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, entry.ThreadID)
		if err != nil {
			return err
		}
		defer windows.CloseHandle(thread)
		_, err = windows.ResumeThread(thread)
		return err
	}
	return fmt.Errorf("find suspended thread: %w", err)
}

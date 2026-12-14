package main

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

func lock(path string, wait bool) (*os.File, error) {
	fd, err := unix.Open(path, unix.O_RDWR|unix.O_CREAT|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	mode := unix.LOCK_EX
	if !wait {
		mode |= unix.LOCK_NB
	}
	for {
		err = unix.Flock(fd, mode)
		if err != unix.EINTR {
			break
		}
	}
	if err != nil {
		f.Close()
		if err == unix.EWOULDBLOCK {
			return nil, errBusy
		}
		return nil, err
	}
	return f, nil
}

func configRoot() string { return xdg("XDG_CONFIG_HOME", ".config") }
func dataRoot() string   { return xdg("XDG_DATA_HOME", ".local/share") }

func xdg(key, fallback string) string {
	if dir := os.Getenv(key); filepath.IsAbs(dir) {
		return filepath.Join(dir, "autodev")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, fallback, "autodev")
}

func syncParent(dir string) error {
	parent, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer parent.Close()
	return parent.Sync()
}

func sameTreePath(a, b string) bool     { return a == b }
func usageTreeMatches(a, b string) bool { return a == b }

var replaceFile = os.Rename

func renameNewConfig(temp, path string) error {
	return unix.Renameat2(unix.AT_FDCWD, temp, unix.AT_FDCWD, path, unix.RENAME_NOREPLACE)
}

const usageOpenFlags = unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_NONBLOCK

func openUsageRoot(path string) (*os.File, error) {
	fd, err := unix.Open(path, usageOpenFlags|unix.O_DIRECTORY, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), path), nil
}

// Descend from an already opened directory, with no symlinks in any component.
// openat is available on all supported Linux versions.
func openUsagePath(root *os.File, path string, directory bool) (*os.File, error) {
	parts := strings.Split(path, string(filepath.Separator))
	parent := root
	for i, part := range parts {
		if part == "" || part == "." || part == ".." {
			if parent != root {
				parent.Close()
			}
			return nil, os.ErrInvalid
		}
		flags := usageOpenFlags
		if directory || i < len(parts)-1 {
			flags |= unix.O_DIRECTORY
		}
		fd, err := unix.Openat(int(parent.Fd()), part, flags, 0)
		if parent != root {
			parent.Close()
		}
		if err != nil {
			return nil, err
		}
		parent = os.NewFile(uintptr(fd), part)
	}
	if !directory {
		info, err := parent.Stat()
		if err != nil || !info.Mode().IsRegular() {
			parent.Close()
			return nil, os.ErrInvalid
		}
	}
	return parent, nil
}

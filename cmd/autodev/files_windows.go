package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func sameTreePath(a, b string) bool {
	if a == b {
		return true
	}
	if !filepath.IsAbs(a) || !filepath.IsAbs(b) {
		return false
	}
	x, err := canonical(a)
	if err != nil {
		return false
	}
	y, err := canonical(b)
	return err == nil && x == y
}

// Native history may outlive a removed worker tree. Resolve only existing
// ancestors and keep the missing names exact, including case. Never use
// this fallback for worktree ownership or opening files.
func historicalTree(path string) (string, error) {
	path = filepath.FromSlash(path)
	if strings.HasPrefix(path, `\\?\`) && len(path) > 6 && path[5] == ':' {
		path = path[4:]
	}
	if !filepath.IsAbs(path) || strings.Contains(`\`+path+`\`, `\..\`) {
		return "", os.ErrInvalid
	}
	path = filepath.Clean(path)
	var tail string
	for {
		resolved, err := canonical(path)
		if err == nil {
			return filepath.Join(resolved, tail), nil
		}
		if !errors.Is(err, os.ErrNotExist) || filepath.Dir(path) == path {
			return "", err
		}
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			return "", os.ErrInvalid
		}
		tail = filepath.Join(filepath.Base(path), tail)
		path = filepath.Dir(path)
	}
}

func usageTreeMatches(a, b string) bool {
	if a == b {
		return true
	}
	x, err := historicalTree(a)
	if err != nil {
		return false
	}
	y, err := historicalTree(b)
	return err == nil && x == y
}

// Windows sandbox tokens can redirect both AppData variables. Keep nested
// AutoDev commands on the launcher's session, configuration and shared locks.
func configRoot() string { return boundRoot("AUTODEV_CONFIG_ROOT", "APPDATA", "Roaming") }
func dataRoot() string   { return boundRoot("AUTODEV_DATA_ROOT", "LOCALAPPDATA", "Local") }
func boundRoot(name, key, folder string) string {
	if root := os.Getenv(name); os.Getenv("AUTODEV_SESSION") != "" && filepath.IsAbs(root) {
		return root
	}
	return appDir(key, folder)
}

func appDir(key, folder string) string {
	root := os.Getenv(key)
	if !filepath.IsAbs(root) {
		home, _ := os.UserHomeDir()
		root = filepath.Join(home, "AppData", folder)
	}
	return filepath.Join(root, "autodev")
}

func runtimeDir() (string, error) {
	dir := filepath.Join(dataRoot(), "runtime")
	if !filepath.IsAbs(dir) {
		return "", os.ErrInvalid
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	f, err := openUsageRoot(dir)
	if err != nil {
		return "", err
	}
	return dir, f.Close()
}

// The sharing denial belongs to the file object. Inherited duplicates keep
// it in force until the last owner exits, including a launcher crash.
func lock(path string, wait bool) (*os.File, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	for {
		h, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_ALWAYS, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
		if err == windows.ERROR_SHARING_VIOLATION {
			if !wait {
				return nil, errBusy
			}
			time.Sleep(15 * time.Millisecond)
			continue
		}
		if err != nil {
			return nil, err
		}
		return checkedFile(h, path, false)
	}
}

func checkedFile(h windows.Handle, path string, dir bool) (*os.File, error) {
	var info windows.ByHandleFileInformation
	err := windows.GetFileInformationByHandle(h, &info)
	if err == nil && (info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || (info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0) != dir) {
		err = os.ErrInvalid
	}
	if err != nil {
		windows.CloseHandle(h)
		return nil, err
	}
	return os.NewFile(uintptr(h), path), nil
}

func move(temp, path string, flags uint32) error {
	from, err := windows.UTF16PtrFromString(temp)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	// Readers may temporarily hold the old file without FILE_SHARE_DELETE.
	for i := 0; ; i++ {
		err = windows.MoveFileEx(from, to, flags|windows.MOVEFILE_WRITE_THROUGH)
		if i >= 20 || (err != windows.ERROR_ACCESS_DENIED && err != windows.ERROR_SHARING_VIOLATION) {
			return err
		}
		time.Sleep(15 * time.Millisecond)
	}
}

func renameNewConfig(temp, path string) error { return move(temp, path, 0) }
func replaceFile(temp, path string) error     { return move(temp, path, windows.MOVEFILE_REPLACE_EXISTING) }
func syncParent(string) error                 { return nil } // MoveFileEx uses write-through.

const shared = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE

func openUsageRoot(path string) (*os.File, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ, shared, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	return checkedFile(h, path, true)
}

// Resolve relative to the pinned directory. Reject even intermediate
// reparse points and alternate data streams.
func openUsagePath(root *os.File, path string, dir bool) (*os.File, error) {
	if !filepath.IsLocal(path) || strings.Contains(path, ":") || filepath.Clean(path) != path || path == "." {
		return nil, os.ErrInvalid
	}
	name, err := windows.NewNTUnicodeString(path)
	if err != nil {
		return nil, err
	}
	oa := windows.OBJECT_ATTRIBUTES{RootDirectory: windows.Handle(root.Fd()), ObjectName: name, Attributes: windows.OBJ_DONT_REPARSE | windows.OBJ_CASE_INSENSITIVE}
	oa.Length = uint32(unsafe.Sizeof(oa))
	kind := uint32(windows.FILE_NON_DIRECTORY_FILE)
	if dir {
		kind = windows.FILE_DIRECTORY_FILE
	}
	var h windows.Handle
	var status windows.IO_STATUS_BLOCK
	err = windows.NtCreateFile(&h, windows.GENERIC_READ|windows.SYNCHRONIZE, &oa, &status, nil, 0, shared, windows.FILE_OPEN, kind|windows.FILE_SYNCHRONOUS_IO_NONALERT, 0, 0)
	if err != nil {
		var nt windows.NTStatus
		if errors.As(err, &nt) {
			err = nt.Errno()
		}
		return nil, err
	}
	return checkedFile(h, filepath.Join(root.Name(), path), dir)
}

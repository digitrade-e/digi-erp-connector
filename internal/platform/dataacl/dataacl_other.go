//go:build !windows

package dataacl

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// ProtectTree does nothing outside Windows (see the package doc).
func ProtectTree(string, TreeOptions) (Report, error) { return Report{}, nil }

// ProtectFile does nothing outside Windows.
func ProtectFile(string) error { return nil }

// FileTrusted is always true outside Windows.
func FileTrusted(string) (bool, error) { return true, nil }

// Writers has nobody to name off Windows.
func Writers(string) ([]string, error) { return []string{}, nil }

// FolderWriters has nobody to name off Windows.
func FolderWriters(string) ([]Writer, error) { return []Writer{}, nil }

// PlanLockdown, ApplyLockdown and RestoreFolder are Windows' (plan 087 review
// R1c): off Windows there is no DACL to lock down.
func PlanLockdown(string, []string, map[string]bool, bool) (LockdownPlan, error) {
	return LockdownPlan{}, errors.New("dataacl: a lock-down is Windows-only")
}

func ApplyLockdown(string, []string, LockdownPlan) (int, error) {
	return 0, errors.New("dataacl: a lock-down is Windows-only")
}

func RestoreFolder(string, []FolderEntry) (int, int, error) {
	return 0, 0, errors.New("dataacl: a lock-down is Windows-only")
}

// LookupAccount resolves no account off Windows.
func LookupAccount(name string) (Account, error) {
	return Account{}, fmt.Errorf("%w: %s (accounts are resolved on Windows only)", ErrAccountUnknown, name)
}

// OpenLog opens path for appending, creating it 0600.
func OpenLog(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
}

// FileID identifies the file object at path (device and inode).
func FileID(path string) (string, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return "", fmt.Errorf("dataacl: no inode for %s", path)
	}
	return fmt.Sprintf("%x-%x", uint64(st.Dev), st.Ino), nil
}

// CreatePrivateDir creates dir (its parent must exist) readable by its owner alone; an error wrapping os.ErrExist when
// it exists (see the Windows one).
func CreatePrivateDir(dir string) error { return os.Mkdir(dir, 0o700) }

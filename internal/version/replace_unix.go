//go:build !windows

package version

import (
	"os"
	"path/filepath"
	"syscall"
)

// ExecutablePath returns the absolute path of the running binary, resolving
// symlinks so restart points at the real executable.
func ExecutablePath() (string, error) {
	p, err := os.Executable()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		return resolved, nil
	}
	return p, nil
}

// Restart replaces the current process image with binary via syscall.Exec so
// the TUI reopens seamlessly in the same terminal.
func Restart(binary string, argv []string) error {
	return syscall.Exec(binary, argv, os.Environ())
}

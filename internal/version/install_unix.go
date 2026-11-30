//go:build !windows

package version

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

func ownedByCurrentUser(path string, fi os.FileInfo) error {
	stat, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) {
		return fmt.Errorf("refusing %s: file is not owned by the current user", path)
	}
	return nil
}

var renameInstalledBinary = os.Rename

func stageBinary(src string, target updateTarget) (string, error) {
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer in.Close()
	out, err := os.CreateTemp(filepath.Dir(target.path), ".picklock-stage-*")
	if err != nil {
		return "", err
	}
	defer func() {
		out.Close()
		if err != nil {
			os.Remove(out.Name())
		}
	}()
	if _, err = io.Copy(out, in); err != nil {
		return "", err
	}
	if err = out.Chmod(target.mode); err != nil {
		return "", err
	}
	if err = out.Sync(); err != nil {
		return "", err
	}
	if err = out.Close(); err != nil {
		return "", err
	}
	return out.Name(), nil
}

func installBinary(self updateTarget, src string) error {
	stage, err := stageBinary(src, self)
	if err != nil {
		return fmt.Errorf("staging picklock: %w", err)
	}
	defer os.Remove(stage)
	if err := self.unchanged(); err != nil {
		return err
	}
	if err := renameInstalledBinary(stage, self.path); err != nil {
		return fmt.Errorf("installing picklock: %w", err)
	}
	return nil
}

// ConsumeUpdateResult is only used by the Windows deferred updater.
func ConsumeUpdateResult(_ []string) (bool, error) {
	return false, nil
}

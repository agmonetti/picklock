package version

import (
	"debug/buildinfo"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	modulePath        = "github.com/agmonetti/picklock"
	mainPackagePath   = modulePath + "/cmd/picklock"
	updateResultPrefx = "--update-result="
)

type updateTarget struct {
	path     string
	mode     os.FileMode
	original os.FileInfo
}

func (target updateTarget) unchanged() error {
	fi, err := os.Lstat(target.path)
	if err != nil {
		return err
	}
	if target.original == nil || !os.SameFile(target.original, fi) {
		return fmt.Errorf("installed binary %s changed during download; refusing to overwrite it", target.path)
	}
	return nil
}

// checkBinaryIdentity is a test seam for verifyBinaryIdentity.
var checkBinaryIdentity = verifyBinaryIdentity

// verifyBinaryIdentity rejects unrelated executables even if their filename
// happens to match. Release builds must also carry the expected version.
func verifyBinaryIdentity(path, expectedVersion string) error {
	info, err := buildinfo.ReadFile(path)
	if err != nil {
		return fmt.Errorf("not a recognizable picklock build: %w", err)
	}
	if info.Path != mainPackagePath || info.Main.Path != modulePath {
		return fmt.Errorf("build identity %q / %q does not match %s", info.Path, info.Main.Path, mainPackagePath)
	}
	want := modulePath + "/internal/version.Version=" + expectedVersion
	var injected bool
	for _, setting := range info.Settings {
		if setting.Key != "-ldflags" {
			continue
		}
		for _, flag := range strings.Fields(setting.Value) {
			if flag == want {
				injected = true
			} else if strings.HasPrefix(flag, modulePath+"/internal/version.Version=") {
				return fmt.Errorf("%s has a different injected build version", path)
			}
		}
	}
	if expectedVersion != "dev" && !injected {
		return fmt.Errorf("%s has no verifiable build version %s", path, expectedVersion)
	}
	return nil
}

func prepareUpdateTarget(path, current string) (updateTarget, error) {
	if path == "" {
		return updateTarget{}, errors.New("missing installed picklock path")
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return updateTarget{}, fmt.Errorf("resolving %s: %w", path, err)
	}
	resolved, err = filepath.Abs(resolved)
	if err != nil {
		return updateTarget{}, err
	}
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	base := filepath.Base(resolved)
	asset, err := AssetBaseName(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return updateTarget{}, err
	}
	if base != "picklock"+ext && base != asset {
		return updateTarget{}, fmt.Errorf("refusing unrecognized picklock destination %s", resolved)
	}
	fi, err := os.Lstat(resolved)
	if err != nil {
		return updateTarget{}, err
	}
	if !fi.Mode().IsRegular() {
		return updateTarget{}, fmt.Errorf("refusing non-regular picklock destination %s", resolved)
	}
	if err := ownedByCurrentUser(resolved, fi); err != nil {
		return updateTarget{}, err
	}
	if err := checkBinaryIdentity(resolved, current); err != nil {
		return updateTarget{}, fmt.Errorf("refusing unowned picklock destination: %w", err)
	}
	// Verify write permission beside the binary before downloading anything.
	probe, err := os.CreateTemp(filepath.Dir(resolved), ".picklock-preflight-*")
	if err != nil {
		return updateTarget{}, fmt.Errorf("cannot write beside %s: %w", resolved, err)
	}
	if err := probe.Close(); err != nil {
		os.Remove(probe.Name())
		return updateTarget{}, err
	}
	if err := os.Remove(probe.Name()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return updateTarget{}, err
	}
	return updateTarget{path: resolved, mode: fi.Mode().Perm(), original: fi}, nil
}

// StripUpdateResultArg removes any internal --update-result=... argument so
// standard flag parsing and restart argv propagation never trip on it.
func StripUpdateResultArg(args []string) []string {
	out := make([]string, 0, len(args))
	for _, a := range args {
		if strings.HasPrefix(a, updateResultPrefx) {
			continue
		}
		out = append(out, a)
	}
	return out
}

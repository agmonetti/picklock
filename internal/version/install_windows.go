//go:build windows

package version

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

func ownedByCurrentUser(path string, _ os.FileInfo) error {
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return fmt.Errorf("reading owner of %s: %w", path, err)
	}
	owner, _, err := sd.Owner()
	if err != nil {
		return err
	}
	if owner == nil {
		return fmt.Errorf("refusing %s: file has no verifiable owner", path)
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	if !owner.Equals(user.User.Sid) {
		return fmt.Errorf("refusing %s: file is not owned by the current user", path)
	}
	return nil
}

func stageWindowsBinary(src string, target updateTarget) (string, error) {
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer in.Close()
	out, err := os.CreateTemp(filepath.Dir(target.path), ".picklock-stage-*.exe")
	if err != nil {
		return "", err
	}
	name := out.Name()
	if _, err = io.Copy(out, in); err == nil {
		err = out.Sync()
	}
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(name)
		return "", err
	}
	return name, nil
}

func reserveWindowsPath(dir, pattern string) (string, error) {
	file, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return "", err
	}
	name := file.Name()
	if err := file.Close(); err != nil {
		os.Remove(name)
		return "", err
	}
	if err := os.Remove(name); err != nil {
		return "", err
	}
	return name, nil
}

func psString(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

func utf16Bytes(s string) []byte {
	units := utf16.Encode([]rune(s))
	out := make([]byte, len(units)*2)
	for i, unit := range units {
		out[i*2] = byte(unit)
		out[i*2+1] = byte(unit >> 8)
	}
	return out
}

func installBinary(self updateTarget, src string) error {
	stage, err := stageWindowsBinary(src, self)
	if err != nil {
		return err
	}
	cleanup := func() { os.Remove(stage) }
	if err := self.unchanged(); err != nil {
		cleanup()
		return err
	}
	backup, err := reserveWindowsPath(filepath.Dir(self.path), ".picklock-backup-*.exe")
	if err != nil {
		cleanup()
		return err
	}
	marker, err := reserveWindowsPath(os.TempDir(), "picklock-update-result-*.txt")
	if err != nil {
		cleanup()
		return err
	}

	ps := fmt.Sprintf(`$ErrorActionPreference = 'Stop'
$self = %s; $stage = %s; $backup = %s; $marker = %s
$result = 'ok'
try {
  $moved = $false
  for ($i = 0; $i -lt 120; $i++) {
    try { Move-Item -LiteralPath $self -Destination $backup -ErrorAction Stop; $moved = $true; break }
    catch { Start-Sleep -Milliseconds 500 }
  }
  if (-not $moved) { throw 'running picklock did not exit before update deadline' }
  Move-Item -LiteralPath $stage -Destination $self -ErrorAction Stop
} catch {
  $result = 'Update failed: ' + $_.ToString()
  try {
    if (Test-Path -LiteralPath $backup) {
      if (Test-Path -LiteralPath $self) { Remove-Item -LiteralPath $self -Force }
      Move-Item -LiteralPath $backup -Destination $self -ErrorAction Stop
    }
  } catch { $result += [Environment]::NewLine + 'Rollback failed: ' + $_.ToString() }
} finally {
  Remove-Item -LiteralPath $stage -Force -ErrorAction SilentlyContinue
}
if ($result -eq 'ok') {
  Set-Content -LiteralPath $marker -Value $result -Encoding UTF8
  $started = $false
  for ($i = 0; $i -lt 5; $i++) {
    try {
      Start-Process -FilePath $self -ArgumentList ('"--update-result=' + $marker + '"') -ErrorAction Stop
      $started = $true
      break
    } catch {
      $launchError = $_.ToString()
      Start-Sleep -Seconds 1
    }
  }
  if ($started) {
    Remove-Item -LiteralPath $backup -Force -ErrorAction SilentlyContinue
    exit
  }
  $result = 'Could not launch new picklock: ' + $launchError
  try {
    if (Test-Path -LiteralPath $backup) {
      if (Test-Path -LiteralPath $self) { Remove-Item -LiteralPath $self -Force }
      Move-Item -LiteralPath $backup -Destination $self -ErrorAction Stop
    }
  } catch { $result += [Environment]::NewLine + 'Rollback failed: ' + $_.ToString() }
}
Set-Content -LiteralPath $marker -Value $result -Encoding UTF8
$launch = $self
if (-not (Test-Path -LiteralPath $launch) -and (Test-Path -LiteralPath $backup)) { $launch = $backup }
Start-Process -FilePath $launch -ArgumentList ('"--update-result=' + $marker + '"') -ErrorAction SilentlyContinue`,
		psString(self.path), psString(stage), psString(backup), psString(marker))

	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-EncodedCommand", base64.StdEncoding.EncodeToString(utf16Bytes(ps)))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	if err := cmd.Start(); err != nil {
		cleanup()
		return fmt.Errorf("starting update stager: %w", err)
	}
	_ = cmd.Process.Release()
	return ErrUpdatePending
}

// ConsumeUpdateResult reads the outcome after the detached updater restarts
// picklock on Windows.
func ConsumeUpdateResult(args []string) (handled bool, err error) {
	var marker string
	for _, arg := range args {
		if strings.HasPrefix(arg, updateResultPrefx) {
			marker = strings.TrimPrefix(arg, updateResultPrefx)
			break
		}
	}
	if marker == "" {
		return false, nil
	}
	base := filepath.Base(marker)
	random := strings.TrimSuffix(strings.TrimPrefix(base, "picklock-update-result-"), ".txt")
	if filepath.Dir(marker) != os.TempDir() || !strings.HasPrefix(base, "picklock-update-result-") ||
		!strings.HasSuffix(base, ".txt") || len(random) < 8 || len(random) > 32 ||
		strings.IndexFunc(random, func(ch rune) bool { return ch < '0' || ch > '9' }) >= 0 {
		return true, errors.New("invalid update result marker path")
	}
	fi, err := os.Lstat(marker)
	if err != nil {
		return true, fmt.Errorf("reading update result: %w", err)
	}
	if !fi.Mode().IsRegular() || fi.Size() > 64*1024 {
		return true, errors.New("invalid update result marker")
	}
	if err := ownedByCurrentUser(marker, fi); err != nil {
		return true, err
	}
	data, err := os.ReadFile(marker)
	if err != nil {
		return true, err
	}
	if err := os.Remove(marker); err != nil {
		return true, err
	}
	result := strings.TrimSpace(strings.TrimPrefix(string(data), "\ufeff"))
	if result != "ok" {
		return true, errors.New(result)
	}
	return true, nil
}

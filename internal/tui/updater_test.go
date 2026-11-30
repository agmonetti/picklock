package tui

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/agmonetti/picklock/internal/version"
)

func TestModel_UpdateFlowSeamlessRestart(t *testing.T) {
	origDelay := updateRestartDelay
	origRun := runUIUpdate
	updateRestartDelay = time.Millisecond
	t.Cleanup(func() {
		updateRestartDelay = origDelay
		runUIUpdate = origRun
	})

	installedTag := ""
	runUIUpdate = func(tag string) error {
		installedTag = tag
		return nil
	}

	m := newModel(t)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})

	// Background check finds a newer version.
	m.Update(updateCheckMsg{latest: "v99.0.0"})
	if m.latestVersion != "v99.0.0" {
		t.Fatalf("latestVersion = %q, want v99.0.0", m.latestVersion)
	}
	if !strings.Contains(m.View(), "[alt+u] update v99.0.0") {
		t.Fatalf("expected footer update hint in view")
	}

	// Open update modal with Alt+U.
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("u"), Alt: true})
	if m.updateStage != "confirm" {
		t.Fatalf("updateStage = %q, want confirm", m.updateStage)
	}
	if !strings.Contains(m.View(), "Install release v99.0.0") {
		t.Fatalf("confirm view missing release tag: %s", m.View())
	}

	// Confirm with Enter -> installing -> installUpdateCmd -> done -> restart.
	_, installCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.updateStage != "installing" {
		t.Fatalf("updateStage = %q, want installing", m.updateStage)
	}
	if installCmd == nil {
		t.Fatal("expected install cmd")
	}

	// Ctrl+C must be ignored while installing.
	_, quitCmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if quitCmd != nil {
		t.Fatal("Ctrl+C must not quit while installing")
	}

	_, schedCmd := m.Update(installCmd())
	if installedTag != "v99.0.0" {
		t.Fatalf("installedTag = %q, want v99.0.0", installedTag)
	}
	if m.updateStage != "done" || !strings.Contains(m.View(), "Restarting picklock") {
		t.Fatalf("expected done/restarting state, stage=%q view=%s", m.updateStage, m.View())
	}
	if schedCmd == nil {
		t.Fatal("expected scheduleRestartCmd")
	}

	msg := schedCmd()
	if _, ok := msg.(updateRestartMsg); !ok {
		t.Fatalf("schedCmd produced %T, want updateRestartMsg", msg)
	}
	_, quitCmd = m.Update(msg)
	if !m.ShouldRestart() || quitCmd == nil {
		t.Fatalf("expected ShouldRestart=true and quit cmd, got shouldRestart=%v quitCmd=%v", m.ShouldRestart(), quitCmd != nil)
	}
}

func TestModel_UpdateFlowWindowsPendingDoesNotSetShouldRestart(t *testing.T) {
	origDelay := updateRestartDelay
	updateRestartDelay = time.Millisecond
	t.Cleanup(func() { updateRestartDelay = origDelay })

	m := newModel(t)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m.latestVersion = "v99.0.0"
	m.updateStage = "installing"

	_, schedCmd := m.Update(updateInstallMsg{err: version.ErrUpdatePending})
	if m.updateStage != "done" || schedCmd == nil {
		t.Fatalf("expected done + scheduled exit, stage=%q cmd=%v", m.updateStage, schedCmd != nil)
	}
	_, quitCmd := m.Update(schedCmd())
	if m.ShouldRestart() {
		t.Fatal("Windows deferred stager must not set ShouldRestart")
	}
	if quitCmd == nil {
		t.Fatal("expected quit cmd for Windows deferred stager")
	}
}

func TestModel_UpdateFlowErrorShowsRollbackAndDismisses(t *testing.T) {
	m := newModel(t)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m.latestVersion = "v99.0.0"
	m.updateStage = "installing"

	m.Update(updateInstallMsg{err: errors.New("checksum mismatch")})
	if m.updateStage != "error" {
		t.Fatalf("updateStage = %q, want error", m.updateStage)
	}
	if !strings.Contains(m.View(), "checksum mismatch") {
		t.Fatalf("error view missing message: %s", m.View())
	}

	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.updateStage != "" {
		t.Fatalf("updateStage = %q after Esc, want empty", m.updateStage)
	}
}

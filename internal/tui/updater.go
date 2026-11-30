package tui

import (
	"errors"
	"fmt"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/agmonetti/picklock/internal/tui/styles"
	"github.com/agmonetti/picklock/internal/version"
)

type updateCheckMsg struct {
	latest string
}

type updateInstallMsg struct {
	err error
}

type updateRestartMsg struct{}

// Test seams for update checking, installation, and restart delay.
var (
	checkLatestRelease = func() (string, error) {
		return version.LatestRelease(version.GithubReleasesURL)
	}
	runUIUpdate = func(tag string) error {
		info, err := version.LatestReleaseInfo(version.GithubReleasesURL)
		if err != nil {
			return err
		}
		if info.TagName != tag {
			return fmt.Errorf("latest release changed from %s to %s; restart picklock to check again", tag, info.TagName)
		}
		selfExe, err := version.ExecutablePath()
		if err != nil {
			return err
		}
		updated, err := info.UpdateCmd(version.Version, selfExe, nil, nil)
		if err != nil {
			return err
		}
		if !updated {
			return fmt.Errorf("release %s was not installed", tag)
		}
		return nil
	}
	updateRestartDelay = 1200 * time.Millisecond
)

func checkUpdateCmd() tea.Cmd {
	return func() tea.Msg {
		tag, err := checkLatestRelease()
		if err != nil {
			return updateCheckMsg{}
		}
		return updateCheckMsg{latest: tag}
	}
}

func installUpdateCmd(tag string) tea.Cmd {
	return func() tea.Msg {
		return updateInstallMsg{err: runUIUpdate(tag)}
	}
}

func scheduleRestartCmd() tea.Cmd {
	return tea.Tick(updateRestartDelay, func(time.Time) tea.Msg {
		return updateRestartMsg{}
	})
}

// ShouldRestart reports whether main should re-exec the newly installed binary.
func (m *Model) ShouldRestart() bool {
	return m.shouldRestart
}

// WithUpdateResult records the outcome reported by a Windows deferred updater.
func (m *Model) WithUpdateResult(err error) *Model {
	if err != nil {
		m.updateStage = "error"
		m.updateErr = err
		return m
	}
	m.updateStage = "done"
	m.updateErr = nil
	m.updateRestarted = true
	return m
}

// Close releases active database connections and background contexts before exit.
func (m *Model) Close() {
	m.cancelNav()
	m.cancelConnect()
	m.cancelQuery()
	m.closeStore()
}

func (m *Model) handleUpdateModalKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch m.updateStage {
	case "confirm":
		switch msg.String() {
		case "y", "enter":
			m.updateStage = "installing"
			m.updateTarget = m.latestVersion
			return m, installUpdateCmd(m.latestVersion)
		case "n", "esc":
			m.updateStage = ""
		}
	case "done":
		if m.updateRestarted && (msg.String() == "enter" || msg.String() == "esc") {
			m.updateStage = ""
			m.updateRestarted = false
		}
	case "error":
		if msg.String() == "enter" || msg.String() == "esc" {
			m.updateStage = ""
			m.updateErr = nil
		}
	}
	return m, nil
}

func (m *Model) handleUpdateInstallMsg(msg updateInstallMsg) tea.Cmd {
	if errors.Is(msg.err, version.ErrUpdatePending) {
		// On Windows a detached stager replaces the binary once picklock exits.
		m.updateStage = "done"
		m.updateErr = nil
		m.latestVersion = ""
		m.pendingRestart = false
		return scheduleRestartCmd()
	}
	if msg.err != nil {
		m.updateStage = "error"
		m.updateErr = msg.err
		m.pendingRestart = false
		return nil
	}
	m.updateStage = "done"
	m.updateErr = nil
	m.latestVersion = ""
	m.pendingRestart = true
	return scheduleRestartCmd()
}

func (m *Model) renderUpdateModal(width, height int) string {
	title := styles.StyleHeader.Render("Update picklock")
	var body string
	switch m.updateStage {
	case "confirm":
		body = fmt.Sprintf(
			"Install release %s (current: %s)?\n\n[y/Enter] Install  [n/Esc] Cancel",
			m.latestVersion, version.Version,
		)
	case "installing":
		body = "Downloading, verifying SHA-256 checksum and installing picklock…\n\nPlease wait."
	case "done":
		if m.updateRestarted {
			body = styles.StyleSuccess.Render("picklock was updated. The new release is running.") + "\n\n[Enter/Esc] Return"
		} else {
			tag := m.updateTarget
			if tag == "" {
				tag = "the new release"
			}
			body = styles.StyleSuccess.Render(fmt.Sprintf("picklock was updated to %s.", tag)) + "\n\nRestarting picklock…"
		}
	case "error":
		errMsg := ""
		if m.updateErr != nil {
			errMsg = m.updateErr.Error()
		}
		body = "Update failed; previous installation retained:\n" + styles.StyleError.Render(errMsg) + "\n\n[Enter/Esc] Return"
	}

	boxW := min(76, max(24, width-8))
	box := styles.StylePaneFocus.Padding(1, 2).Width(boxW).Render(title + "\n\n" + body)
	return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, box)
}

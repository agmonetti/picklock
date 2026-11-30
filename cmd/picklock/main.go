// Command picklock is a terminal database browser.
package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/agmonetti/picklock/internal/conn"
	_ "github.com/agmonetti/picklock/internal/store/cassandra" // registers Cassandra
	_ "github.com/agmonetti/picklock/internal/store/mongo"     // registers MongoDB
	_ "github.com/agmonetti/picklock/internal/store/mssql"     // registers SQL Server
	_ "github.com/agmonetti/picklock/internal/store/mysql"     // registers MySQL and MariaDB
	_ "github.com/agmonetti/picklock/internal/store/neo4j"     // registers Neo4j
	_ "github.com/agmonetti/picklock/internal/store/postgres"  // registers PostgreSQL
	_ "github.com/agmonetti/picklock/internal/store/redis"     // registers Redis
	_ "github.com/agmonetti/picklock/internal/store/sqlite"    // registers SQLite
	"github.com/agmonetti/picklock/internal/tui"
	"github.com/agmonetti/picklock/internal/version"
)

var (
	runRestart  = version.Restart
	resolveSelf = version.ExecutablePath
)

func handleProgramExit(m tea.Model, err error, rawArgs []string) error {
	if err != nil {
		return err
	}
	if model, ok := m.(*tui.Model); ok && model.ShouldRestart() {
		selfExe, err := resolveSelf()
		if err != nil {
			return fmt.Errorf("cannot determine executable path for restart: %w", err)
		}
		args := restartArgs(selfExe, rawArgs)
		return runRestart(selfExe, args)
	}
	return nil
}

func restartArgs(selfExe string, rawArgs []string) []string {
	cleaned := version.StripUpdateResultArg(rawArgs)
	args := make([]string, 0, len(cleaned)+1)
	args = append(args, selfExe)
	for _, a := range cleaned {
		if a == "--update" || a == "-update" {
			continue
		}
		args = append(args, a)
	}
	return args
}

func main() {
	handled, updateResult := version.ConsumeUpdateResult(os.Args[1:])
	if handled && updateResult != nil {
		fmt.Fprintf(os.Stderr, "picklock: update failed: %v\n", updateResult)
		os.Exit(1)
	}
	cleanArgs := version.StripUpdateResultArg(os.Args[1:])

	fs := flag.NewFlagSet(os.Args[0], flag.ExitOnError)
	printLayout := fs.Bool("print-layout", false, "print the layout as text and exit (debug)")
	layoutW := fs.Int("width", 0, "force the terminal width for --print-layout (0 = detect)")
	layoutH := fs.Int("height", 0, "force the terminal height for --print-layout (0 = detect)")
	readOnly := fs.Bool("read-only", false, "open every connection read-only (all engines)")
	showVersion := fs.Bool("version", false, "print the build version and exit")
	showVersionShort := fs.Bool("v", false, "print the build version and exit")
	doUpdate := fs.Bool("update", false, "check for and install the latest release")
	_ = fs.Parse(cleanArgs)

	if *showVersion || *showVersionShort {
		fmt.Println(version.Version)
		return
	}
	if *doUpdate {
		os.Exit(runUpdate(cleanArgs))
	}
	if *printLayout {
		os.Exit(tui.PrintLayout(*layoutW, *layoutH))
	}
	if fs.NArg() > 1 {
		fmt.Fprintln(os.Stderr, "picklock: too many arguments — flags go before the DSN: picklock --read-only ./db.sqlite")
		os.Exit(1)
	}

	// optional DSN: `picklock ./db.sqlite` or `picklock postgres://...` connect
	// immediately, skipping the connection screen
	opts := tui.NewOpts{GlobalReadOnly: *readOnly}
	if fs.NArg() == 1 {
		cfg, err := conn.ParseDSN(fs.Arg(0))
		if err != nil {
			fmt.Fprintf(os.Stderr, "picklock: %v\n", err)
			os.Exit(1)
		}
		opts.InitialCfg = &cfg
	}

	model := tui.New(opts)
	if handled {
		model = model.WithUpdateResult(nil)
	}
	defer model.Close()

	// Cell motion reports mouse movement only while a button is held, which is
	// exactly what the pane resize drag needs.
	p := tea.NewProgram(model, tea.WithAltScreen(), tea.WithMouseCellMotion())
	finalModel, err := p.Run()
	if err := handleProgramExit(finalModel, err, cleanArgs); err != nil {
		model.Close()
		fmt.Fprintf(os.Stderr, "picklock: %v\n", err)
		os.Exit(1)
	}
}

func runUpdate(rawArgs []string) int {
	info, err := version.LatestReleaseInfo(version.GithubReleasesURL)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Update check failed: %v\n", err)
		return 1
	}
	if version.Compare(version.Version, info.TagName) >= 0 {
		fmt.Printf("Already up to date (%s).\n", version.Version)
		return 0
	}

	fmt.Printf("A new release (%s) is available; you are running %s.\n", info.TagName, version.Version)

	selfExe, err := resolveSelf()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Cannot determine current binary path: %v\n", err)
		return 1
	}

	confirm := func(prompt string) bool {
		fmt.Printf("%s [y/N] ", prompt)
		reader := bufio.NewReader(os.Stdin)
		line, _ := reader.ReadString('\n')
		line = strings.TrimSpace(strings.ToLower(line))
		return line == "y" || line == "yes"
	}
	progress := func(msg string) {
		fmt.Print(msg)
	}

	updated, err := info.UpdateCmd(version.Version, selfExe, confirm, progress)
	if errors.Is(err, version.ErrUpdatePending) {
		return 0
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "Update failed: %v\n", err)
		return 1
	}
	if !updated {
		return 0
	}

	if err := runRestart(selfExe, restartArgs(selfExe, rawArgs)); err != nil {
		fmt.Fprintf(os.Stderr, "Updated but could not restart: %v\n", err)
		return 1
	}
	return 0
}

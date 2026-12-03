package main

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/fluffynuts/gh-action/internal/actions"
)

const (
	ansiRed   = "\x1b[31m"
	ansiGreen = "\x1b[32m"
	ansiReset = "\x1b[0m"
)

const exitUpgradesAvailable = 2

// runStatus lists the actions each workflow file uses, with the latest
// version beside any that has an upgrade. status always exits 0 for a repo it
// could read; verify exits 2 when upgrades are available, else 1 if some
// action couldn't be checked.
func runStatus(ctx context.Context, client tagLister, path string, verify, color bool, stdout, stderr io.Writer) int {
	githubDir, err := actions.FindGithubDir(path)
	if err != nil {
		fmt.Fprintln(stderr, "gh-action:", err)
		return 1
	}
	fmt.Fprintln(stderr, describeRepository(githubDir))
	uses, skipped, err := actions.Scan(githubDir)
	if err != nil {
		fmt.Fprintln(stderr, "gh-action:", err)
		return 1
	}
	for _, s := range skipped {
		fmt.Fprintf(stderr, "Skipping %s@%s (%s:%d): %s\n", s.Action, s.Ref, s.File, s.Line+1, s.Reason)
	}
	if len(uses) == 0 {
		fmt.Fprintln(stdout, "No versioned actions found in "+githubDir)
		return 0
	}
	tags, failed := fetchTags(ctx, client, uses, stderr)

	paint := func(code, text string) string {
		if !color {
			return text
		}
		return code + text + ansiReset
	}
	width := 0
	for _, u := range uses {
		width = max(width, len(u.Action))
	}

	upgradesAvailable := false
	currentFile := ""
	for _, u := range uses {
		if u.File != currentFile {
			currentFile = u.File
			fmt.Fprintln(stdout, displayName(githubDir, u.File))
		}
		line := fmt.Sprintf("  - %-*s  ", width, u.Action)
		switch upgrade, ok := actions.FindUpgradeForUse(u, tags[u.Repo]); {
		case failed[u.Repo]:
			line += u.Version + " (latest unknown)"
		case ok:
			upgradesAvailable = true
			latest := upgrade.To.Tag.Name
			if upgrade.Refresh {
				latest = "new commit"
			}
			line += paint(ansiRed, u.Version) + " (" + paint(ansiGreen, latest) + ")"
		default:
			line += paint(ansiGreen, u.Version)
		}
		fmt.Fprintln(stdout, line)
	}

	switch {
	case verify && upgradesAvailable:
		return exitUpgradesAvailable
	case verify && len(failed) > 0:
		return 1
	}
	return 0
}

// displayName is file relative to the .github folder, without the workflows/
// prefix, so release.yml rather than the full path.
func displayName(githubDir, file string) string {
	rel, err := filepath.Rel(githubDir, file)
	if err != nil {
		return file
	}
	return strings.TrimPrefix(filepath.ToSlash(rel), "workflows/")
}

package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// addToUserPathFn is swapped out by tests, so they don't edit the real PATH.
var addToUserPathFn = addToUserPath

func exeName() string {
	if runtime.GOOS == "windows" {
		return "gh-action.exe"
	}
	return "gh-action"
}

// defaultInstallPath is ~/.local/bin/gh-action, on every platform.
func defaultInstallPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "bin", exeName()), nil
}

// install copies the running binary into ~/.local/bin.
func install(stdout, stderr io.Writer) int {
	self, err := os.Executable()
	if err != nil {
		fmt.Fprintln(stderr, "gh-action:", err)
		return 1
	}
	dest, err := defaultInstallPath()
	if err != nil {
		fmt.Fprintln(stderr, "gh-action:", err)
		return 1
	}
	return installTo(self, dest, stdout, stderr)
}

// installTo copies the binary at src to dest, and makes sure dest's folder is
// on PATH, or says it isn't.
func installTo(src, dest string, stdout, stderr io.Writer) int {
	if same, _ := sameFile(src, dest); same {
		fmt.Fprintln(stdout, dest+" is this binary already; nothing to copy")
	} else {
		if err := copyExecutable(src, dest); err != nil {
			fmt.Fprintln(stderr, "gh-action:", err)
			return 1
		}
		fmt.Fprintln(stdout, "Installed "+dest)
	}
	if dir := filepath.Dir(dest); !dirOnPath(dir) {
		warnNotOnPath(dir, stderr)
	}
	return 0
}

// warnNotOnPath says dir isn't on PATH. On Windows it adds dir to the user's
// PATH too, which only terminals started afterwards will see.
func warnNotOnPath(dir string, stderr io.Writer) {
	if runtime.GOOS != "windows" {
		fmt.Fprintf(stderr, "Warning: %s is not in your PATH; add it to your shell's startup file (e.g. export PATH=\"$HOME/.local/bin:$PATH\") to run gh-action by name\n", dir)
		return
	}
	added, err := addToUserPathFn(dir)
	switch {
	case err != nil:
		fmt.Fprintf(stderr, "Warning: %s is not in your PATH and adding it failed (%v); add it yourself to run gh-action by name\n", dir, err)
	case added:
		fmt.Fprintf(stderr, "Warning: added %s to your user PATH; it is only available in a new terminal, so restart yours to run gh-action by name\n", dir)
	default:
		fmt.Fprintf(stderr, "Warning: %s is in your user PATH but not this terminal's; restart your terminal to run gh-action by name\n", dir)
	}
}

func dirOnPath(dir string) bool {
	for _, p := range filepath.SplitList(os.Getenv("PATH")) {
		p, dir := filepath.Clean(p), filepath.Clean(dir)
		if p == dir || (runtime.GOOS == "windows" && strings.EqualFold(p, dir)) {
			return true
		}
	}
	return false
}

func sameFile(a, b string) (bool, error) {
	ai, err := os.Stat(a)
	if err != nil {
		return false, err
	}
	bi, err := os.Stat(b)
	if err != nil {
		return false, err
	}
	return os.SameFile(ai, bi), nil
}

// copyExecutable writes src to a temp file beside dest and renames it into
// place, so replacing a binary that is running (or being read) is safe. On
// Windows a running exe can't be overwritten but can be renamed, so the old
// one is moved aside first.
func copyExecutable(src, dest string) (err error) {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".gh-action-install-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			os.Remove(tmp.Name())
		}
	}()
	if _, err = io.Copy(tmp, in); err != nil {
		tmp.Close()
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = os.Chmod(tmp.Name(), 0o755); err != nil {
		return err
	}
	if runtime.GOOS != "windows" {
		return os.Rename(tmp.Name(), dest)
	}
	aside := dest + ".old"
	os.Remove(aside)
	movedAside := false
	if _, statErr := os.Stat(dest); statErr == nil {
		if err = os.Rename(dest, aside); err != nil {
			return err
		}
		movedAside = true
	}
	if err = os.Rename(tmp.Name(), dest); err != nil {
		if movedAside {
			os.Rename(aside, dest)
		}
		return err
	}
	return nil
}

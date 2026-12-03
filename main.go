// gh-action manages the versions of GitHub Actions used by a repository.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"

	"github.com/fluffynuts/gh-action/internal/github"
	"github.com/fluffynuts/gh-action/internal/prompt"
)

const usage = `gh-action — manage the versions of GitHub Actions in a repository

Usage:
  gh-action show <action>              list an action's latest versions
  gh-action upgrade [-f] [path]        upgrade the actions used by a repository
  gh-action status [path]              list each workflow's actions and their versions
  gh-action verify [path]              like status, but exit with code 2 if upgrades are available
  gh-action --install                  copy this binary to ~/.local/bin
  gh-action --upgrade                  download and install the latest gh-action
  gh-action --version

<action> is owner/name, or just a name for an official action:
"checkout" means "actions/checkout".

upgrade looks for the closest .github folder from path (default: the current
folder) upwards, and offers every action that has a newer version, all
pre-checked. Space toggles an item; enter upgrades the checked ones.
  -f, --force   upgrade everything without asking (for cron jobs and CI)

Set GITHUB_TOKEN (or sign in with the gh CLI) to avoid GitHub's low rate limit
for anonymous callers.
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	switch args[0] {
	case "-h", "--help", "help":
		fmt.Fprint(stdout, usage)
		return 0
	case "--version", "-v":
		fmt.Fprintln(stdout, versionString())
		return 0
	case "--install":
		return install(stdout, stderr)
	case "--upgrade":
		return upgradeSelf(stdout, stderr)
	case "show":
		if len(args) != 2 {
			fmt.Fprintln(stderr, "gh-action: show takes exactly one action, e.g. gh-action show checkout")
			return 2
		}
		return runShow(ctx, github.NewClient(), args[1], stdout, stderr)
	case "status", "verify":
		path, err := parsePathArg(args[0], args[1:])
		if err != nil {
			fmt.Fprintln(stderr, "gh-action:", err)
			return 2
		}
		return runStatus(ctx, github.NewClient(), path, args[0] == "verify", useColor(stdout), stdout, stderr)
	case "upgrade":
		opts, err := parseUpgradeArgs(args[1:])
		if err != nil {
			fmt.Fprintln(stderr, "gh-action:", err)
			return 2
		}
		interactive := stdin == io.Reader(os.Stdin) && prompt.IsInteractive()
		return runUpgrade(ctx, github.NewClient(), opts, interactive, stdin, stdout, stderr)
	default:
		fmt.Fprintf(stderr, "gh-action: unknown command %q\n\n%s", args[0], usage)
		return 2
	}
}

type upgradeOptions struct {
	force bool
	path  string
}

func parseUpgradeArgs(args []string) (upgradeOptions, error) {
	opts := upgradeOptions{path: "."}
	havePath := false
	for _, a := range args {
		switch {
		case a == "-f" || a == "--force":
			opts.force = true
		case strings.HasPrefix(a, "-"):
			return opts, fmt.Errorf("unknown option %q for upgrade", a)
		case havePath:
			return opts, fmt.Errorf("upgrade takes at most one path")
		default:
			opts.path, havePath = a, true
		}
	}
	return opts, nil
}

func parsePathArg(verb string, args []string) (string, error) {
	switch len(args) {
	case 0:
		return ".", nil
	case 1:
		if strings.HasPrefix(args[0], "-") {
			return "", fmt.Errorf("unknown option %q for %s", args[0], verb)
		}
		return args[0], nil
	}
	return "", fmt.Errorf("%s takes at most one path", verb)
}

// useColor is true when stdout is a terminal and NO_COLOR isn't set.
func useColor(stdout io.Writer) bool {
	f, ok := stdout.(*os.File)
	if !ok || os.Getenv("NO_COLOR") != "" || !prompt.IsTerminal(f) {
		return false
	}
	prompt.EnableColor(f)
	return true
}

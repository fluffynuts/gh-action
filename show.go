package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/fluffynuts/gh-action/internal/actions"
	"github.com/fluffynuts/gh-action/internal/github"
)

const versionsShown = 10

type tagLister interface {
	Tags(ctx context.Context, repo string) ([]actions.Tag, error)
}

type describer interface {
	tagLister
	Description(ctx context.Context, repo string) (string, error)
}

// actionRepo turns what the user typed into owner/repo: "checkout" is the
// official actions/checkout; "owner/name" (optionally with a sub-path or
// @version) is taken as it is.
func actionRepo(arg string) (string, error) {
	arg, _, _ = strings.Cut(arg, "@")
	parts := strings.Split(arg, "/")
	switch {
	case arg == "" || parts[0] == "":
		return "", errors.New("no action name given")
	case len(parts) == 1:
		return "actions/" + parts[0], nil
	case parts[1] == "":
		return "", fmt.Errorf("%q is not owner/name", arg)
	}
	return parts[0] + "/" + parts[1], nil
}

// runShow prints an action's name and description, then its latest versions,
// newest first.
func runShow(ctx context.Context, client describer, arg string, stdout, stderr io.Writer) int {
	repo, err := actionRepo(arg)
	if err != nil {
		fmt.Fprintln(stderr, "gh-action:", err)
		return 2
	}
	tags, err := client.Tags(ctx, repo)
	if err != nil {
		reportLookupError(stderr, repo, err)
		return 1
	}
	releases := actions.WithoutFloating(actions.Releases(tags, false))
	if len(releases) == 0 {
		fmt.Fprintf(stderr, "gh-action: %s has no versioned tags\n", repo)
		return 1
	}
	description, err := client.Description(ctx, repo)
	if err != nil {
		fmt.Fprintf(stderr, "Warning: couldn't read the description of %s: %v\n", repo, err)
	}
	if description != "" {
		fmt.Fprintf(stdout, "%s - %s\n", repo, description)
	} else {
		fmt.Fprintln(stdout, repo)
	}
	for _, r := range releases[:min(versionsShown, len(releases))] {
		fmt.Fprintln(stdout, "  "+r.Tag.Name)
	}
	return 0
}

func reportLookupError(stderr io.Writer, repo string, err error) {
	var nf *github.NotFoundError
	if errors.As(err, &nf) {
		fmt.Fprintf(stderr, "gh-action: can't find %s on GitHub (is it owner/name? private repositories need a token)\n", repo)
		return
	}
	fmt.Fprintf(stderr, "gh-action: %s: %v\n", repo, err)
}

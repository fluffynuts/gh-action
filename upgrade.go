package main

import (
	"context"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"

	"github.com/fluffynuts/gh-action/internal/actions"
	"github.com/fluffynuts/gh-action/internal/prompt"
)

const lookupConcurrency = 8

// candidate is one action at one pinned version, everywhere it appears, and
// what it would move to.
type candidate struct {
	action     string
	from       string
	to         string
	newRef     string
	major      bool
	uses       []actions.Use
	shaPinned  bool
	refresh    bool
	newVersion string
}

func (c candidate) label(width int) string {
	s := fmt.Sprintf("%-*s  %s → %s", width, c.action, c.from, c.to)
	if c.major {
		s += " (major)"
	}
	switch {
	case c.refresh:
		s += " (new commit)"
	case c.shaPinned:
		s += " (SHA)"
	}
	return s
}

func runUpgrade(ctx context.Context, client tagLister, opts upgradeOptions, interactive bool, stdin io.Reader, stdout, stderr io.Writer) int {
	githubDir, err := actions.FindGithubDir(opts.path)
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
		fmt.Fprintln(stdout, "Nothing to do: no versioned actions found in "+githubDir)
		return 0
	}

	candidates, lookupFailures := findCandidates(ctx, client, uses, stderr)
	if len(candidates) == 0 {
		fmt.Fprintln(stdout, "Nothing to do: every action is up to date")
		if lookupFailures > 0 {
			return 1
		}
		return 0
	}

	chosen, ok := choose(candidates, opts.force, interactive, stdin, stdout)
	if !ok {
		fmt.Fprintln(stdout, "Cancelled; nothing was changed")
		return 0
	}
	if len(chosen) == 0 {
		fmt.Fprintln(stdout, "Nothing selected; nothing was changed")
		return 0
	}

	var changes []actions.Change
	for _, c := range chosen {
		for _, u := range c.uses {
			changes = append(changes, actions.Change{Use: u, NewRef: c.newRef, NewVersion: c.newVersion})
		}
	}
	if err := actions.Apply(changes); err != nil {
		fmt.Fprintln(stderr, "gh-action:", err)
		return 1
	}
	for _, c := range chosen {
		fmt.Fprintf(stdout, "Upgraded %s %s → %s (%s)\n", c.action, c.from, c.to, plural(len(c.uses), "use"))
	}
	if lookupFailures > 0 {
		return 1
	}
	return 0
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// fetchTags asks for the tags of every distinct repository in uses (a few at
// a time). Repositories that can't be checked are reported on stderr and
// returned in failed.
func fetchTags(ctx context.Context, client tagLister, uses []actions.Use, stderr io.Writer) (tags map[string][]actions.Tag, failed map[string]bool) {
	var repos []string
	seen := map[string]bool{}
	for _, u := range uses {
		if !seen[u.Repo] {
			seen[u.Repo] = true
			repos = append(repos, u.Repo)
		}
	}
	fmt.Fprintf(stderr, "Checking %s...\n", plural(len(repos), "action"))

	tags = make(map[string][]actions.Tag, len(repos))
	failed = map[string]bool{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, lookupConcurrency)
	for _, repo := range repos {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			t, err := client.Tags(ctx, repo)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				failed[repo] = true
				reportLookupError(stderr, repo, err)
				return
			}
			tags[repo] = t
		}()
	}
	wg.Wait()
	return tags, failed
}

// findCandidates returns the upgrades on offer, ordered by action name.
// lookupFailures counts repositories that couldn't be checked.
func findCandidates(ctx context.Context, client tagLister, uses []actions.Use, stderr io.Writer) (candidates []candidate, lookupFailures int) {
	tags, failed := fetchTags(ctx, client, uses, stderr)

	groups := map[string]*candidate{}
	var order []string
	for _, u := range uses {
		if failed[u.Repo] {
			continue
		}
		upgrade, ok := actions.FindUpgradeForUse(u, tags[u.Repo])
		if !ok {
			continue
		}
		newRef := upgrade.To.Tag.Name
		if u.IsSHA {
			newRef = upgrade.To.Tag.Commit
			if newRef == "" {
				fmt.Fprintf(stderr, "Skipping %s: GitHub gave no commit for %s\n", u.Action, upgrade.To.Tag.Name)
				continue
			}
		}
		key := u.Action + "@" + u.Ref + "#" + u.Version
		g, exists := groups[key]
		if !exists {
			g = &candidate{
				action: u.Action, from: u.Version, to: upgrade.To.Tag.Name, newRef: newRef,
				major: upgrade.Major, shaPinned: u.IsSHA, refresh: upgrade.Refresh, newVersion: upgrade.To.Tag.Name,
			}
			groups[key] = g
			order = append(order, key)
		}
		g.uses = append(g.uses, u)
	}
	for _, k := range order {
		candidates = append(candidates, *groups[k])
	}
	sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].action < candidates[j].action })
	return candidates, len(failed)
}

// choose decides which candidates to apply: all of them when force is set,
// else whatever the user leaves checked. ok is false when they cancel.
func choose(candidates []candidate, force, interactive bool, stdin io.Reader, stdout io.Writer) (chosen []candidate, ok bool) {
	width := 0
	for _, c := range candidates {
		width = max(width, len(c.action))
	}
	labels := make([]string, len(candidates))
	checked := make([]bool, len(candidates))
	for i, c := range candidates {
		labels[i] = c.label(width)
		checked[i] = true
	}
	fmt.Fprintln(stdout, "The following actions have available upgrades:")

	if !force && interactive {
		picked, ok, err := prompt.RunChecklist(labels, checked)
		if err == nil {
			if !ok {
				return nil, false
			}
			for _, i := range picked {
				chosen = append(chosen, candidates[i])
			}
			return chosen, true
		}
		fmt.Fprintf(stdout, "(couldn't use the interactive list: %v)\n", err)
	}

	fmt.Fprintln(stdout, "[x] "+strings.Join(labels, "\n[x] "))
	if force {
		return candidates, true
	}
	if !prompt.Confirm(stdin, stdout, "Upgrade all?") {
		return nil, false
	}
	return candidates, true
}

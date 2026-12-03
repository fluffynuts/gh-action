package main

import (
	"context"
	"net/url"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// describeRepository is the line printed before a command's work: the
// repository root, and its remote's URL when git can say what it is.
func describeRepository(githubDir string) string {
	root := filepath.Dir(githubDir)
	if remote := remoteURL(root); remote != "" {
		return "repository: " + root + " (" + remote + ")"
	}
	return "repository: " + root
}

// remoteURL is the URL of origin, else of the first remote git lists, as a browsable https URL (see browsableURL). Empty when root has no remotes or git isn't
// available: the URL is only context, so its absence is not an error.
func remoteURL(root string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", "-C", root, "config", "--get-regexp", `^remote\..*\.url$`).Output()
	if err != nil {
		return ""
	}
	first := ""
	for _, line := range strings.Split(string(out), "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok {
			continue
		}
		if key == "remote.origin.url" {
			return browsableURL(value)
		}
		if first == "" {
			first = value
		}
	}
	return browsableURL(first)
}

var scpStyle = regexp.MustCompile(`^(?:[^@/:\s]+@)?([^/:\s]+):(.+)$`)

// browsableURL turns a remote into the https URL a person can open: ssh,
// scp-style and git:// remotes become https, ".git" is dropped, and any
// credentials are removed. Anything that isn't a network URL (a local path)
// is returned as it is.
func browsableURL(raw string) string {
	host, path := "", ""
	if u, err := url.Parse(raw); err == nil && u.Scheme != "" && u.Host != "" {
		switch u.Scheme {
		case "http", "https", "ssh", "git":
			host, path = u.Hostname(), u.Path
		}
	} else if m := scpStyle.FindStringSubmatch(raw); m != nil && !strings.Contains(raw, "://") && !filepath.IsAbs(raw) {
		host, path = m[1], "/"+strings.TrimPrefix(m[2], "/")
	}
	if host == "" {
		return raw
	}
	return "https://" + host + strings.TrimSuffix(path, ".git")
}

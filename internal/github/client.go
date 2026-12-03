// Package github is the small part of the GitHub REST API gh-action needs.
package github

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/fluffynuts/gh-action/internal/actions"
	"gopkg.in/yaml.v3"
)

// APIURLVariable names the environment variable that points the client at
// another API host (GitHub Enterprise, or a stand-in for tests).
const APIURLVariable = "GH_ACTION_API_URL"

const defaultAPIURL = "https://api.github.com"

// maxTagPages is a guard against a misbehaving server, not a limit anyone
// should meet: a repository with more tags than this is an error, because
// quietly using only some of its tags could report an old version as the
// latest.
const maxTagPages = 30

// Client talks to the GitHub API.
type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

// NewClient builds a client from the environment: the API URL override and a
// token from GITHUB_TOKEN, GH_TOKEN or `gh auth token`. Without a token it
// calls anonymously, which GitHub limits to 60 requests an hour.
func NewClient() *Client {
	base := os.Getenv(APIURLVariable)
	if base == "" {
		base = defaultAPIURL
	}
	return &Client{BaseURL: strings.TrimRight(base, "/"), Token: findToken(), HTTP: &http.Client{Timeout: 30 * time.Second}}
}

func findToken() string {
	for _, name := range []string{"GITHUB_TOKEN", "GH_TOKEN"} {
		if v := strings.TrimSpace(os.Getenv(name)); v != "" {
			return v
		}
	}
	if _, err := exec.LookPath("gh"); err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "gh", "auth", "token").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// NotFoundError is returned when a repository or file doesn't exist.
type NotFoundError struct{ What string }

func (e *NotFoundError) Error() string { return e.What + " not found" }

func (c *Client) get(ctx context.Context, path, accept string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "gh-action")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("asking GitHub for %s: %w", path, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	switch {
	case resp.StatusCode == http.StatusOK:
		return body, nil
	case resp.StatusCode == http.StatusNotFound:
		return nil, &NotFoundError{What: path}
	case resp.StatusCode == http.StatusForbidden && resp.Header.Get("X-RateLimit-Remaining") == "0":
		hint := "set GITHUB_TOKEN (or run `gh auth login`) to raise the limit"
		if c.Token != "" {
			hint = "wait for the limit to reset"
		}
		return nil, fmt.Errorf("GitHub's API rate limit is used up: %s", hint)
	default:
		return nil, fmt.Errorf("GET %s: %s", path, resp.Status)
	}
}

// Tags lists a repository's tags, with the commit each points at.
func (c *Client) Tags(ctx context.Context, repo string) ([]actions.Tag, error) {
	var all []actions.Tag
	for page := 1; ; page++ {
		body, err := c.get(ctx, fmt.Sprintf("/repos/%s/tags?per_page=100&page=%d", repo, page), "application/vnd.github+json")
		if err != nil {
			if nf, ok := err.(*NotFoundError); ok {
				return nil, &NotFoundError{What: "repository " + repo + " (" + nf.What + ")"}
			}
			return nil, err
		}
		var batch []struct {
			Name   string `json:"name"`
			Commit struct {
				SHA string `json:"sha"`
			} `json:"commit"`
		}
		if err := json.Unmarshal(body, &batch); err != nil {
			return nil, fmt.Errorf("reading tags of %s: %w", repo, err)
		}
		for _, t := range batch {
			all = append(all, actions.Tag{Name: t.Name, Commit: t.Commit.SHA})
		}
		if len(batch) > 0 && page > maxTagPages {
			return nil, fmt.Errorf("%s has more than %d tags, more than gh-action will read", repo, maxTagPages*100)
		}
		if len(batch) < 100 {
			return all, nil
		}
	}
}

// Description is the action's own description from its action.yml, falling
// back to the repository's. Empty when neither has one.
func (c *Client) Description(ctx context.Context, repo string) (string, error) {
	for _, file := range []string{"action.yml", "action.yaml"} {
		body, err := c.get(ctx, fmt.Sprintf("/repos/%s/contents/%s", repo, url.PathEscape(file)), "application/vnd.github.raw+json")
		if err != nil {
			if _, ok := err.(*NotFoundError); ok {
				continue
			}
			return "", err
		}
		var def struct {
			Description string `yaml:"description"`
		}
		if err := yaml.Unmarshal(body, &def); err == nil && strings.TrimSpace(def.Description) != "" {
			return oneLine(def.Description), nil
		}
	}
	body, err := c.get(ctx, "/repos/"+repo, "application/vnd.github+json")
	if err != nil {
		return "", err
	}
	var info struct {
		Description string `json:"description"`
	}
	if err := json.Unmarshal(body, &info); err != nil {
		return "", err
	}
	return oneLine(info.Description), nil
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

package github

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTagsPagesAndSendsToken(t *testing.T) {
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		if r.URL.Query().Get("page") == "1" {
			var parts []string
			for i := 0; i < 100; i++ {
				parts = append(parts, fmt.Sprintf(`{"name":"v1.0.%d","commit":{"sha":"c%d"}}`, i, i))
			}
			fmt.Fprintf(w, "[%s]", strings.Join(parts, ","))
			return
		}
		fmt.Fprint(w, `[{"name":"v2.0.0","commit":{"sha":"abc"}}]`)
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, Token: "tok", HTTP: srv.Client()}
	tags, err := c.Tags(context.Background(), "actions/checkout")
	if err != nil {
		t.Fatal(err)
	}
	if len(tags) != 101 || tags[100].Name != "v2.0.0" || tags[100].Commit != "abc" {
		t.Fatalf("unexpected tags: %d", len(tags))
	}
	if auth != "Bearer tok" {
		t.Fatalf("auth header: %q", auth)
	}
}

func TestDescriptionPrefersActionYml(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/contents/action.yml") {
			fmt.Fprint(w, "name: Checkout\ndescription: >\n  Check out a repo\n  nicely\n")
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, HTTP: srv.Client()}
	got, err := c.Description(context.Background(), "actions/checkout")
	if err != nil || got != "Check out a repo nicely" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestDescriptionFallsBackToRepository(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/repos/o/r" {
			fmt.Fprint(w, `{"description":"from the repo"}`)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, HTTP: srv.Client()}
	got, err := c.Description(context.Background(), "o/r")
	if err != nil || got != "from the repo" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestMissingRepositoryIsNotFound(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, HTTP: srv.Client()}
	_, err := c.Tags(context.Background(), "no/such")
	if _, ok := err.(*NotFoundError); !ok {
		t.Fatalf("want NotFoundError, got %v", err)
	}
}

func TestRateLimitHintsAtToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, HTTP: srv.Client()}
	_, err := c.Tags(context.Background(), "a/b")
	if err == nil || !strings.Contains(err.Error(), "GITHUB_TOKEN") {
		t.Fatalf("got %v", err)
	}
}

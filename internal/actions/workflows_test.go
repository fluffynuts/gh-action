package actions

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestFindGithubDir(t *testing.T) {
	root := t.TempDir()
	root, _ = filepath.EvalSymlinks(root)
	write(t, filepath.Join(root, ".github", "workflows", "a.yml"), "")
	write(t, filepath.Join(root, "src", "deep", "x.txt"), "")

	for _, start := range []string{root, filepath.Join(root, "src"), filepath.Join(root, "src", "deep"), filepath.Join(root, ".github")} {
		got, err := FindGithubDir(start)
		if err != nil || got != filepath.Join(root, ".github") {
			t.Errorf("from %s: got %q, %v", start, got, err)
		}
	}
	if _, err := FindGithubDir(t.TempDir()); err == nil {
		t.Error("expected an error with no .github above")
	}
}

const workflow = `name: ci
on: push
jobs:
  build:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v3
      - uses: "actions/setup-node@v3.1.0"  # keep me
        with:
          node-version: 20
      - uses: actions/cache@0123456789abcdef0123456789abcdef01234567 # v3.0.1 pinned
      - uses: actions/upload-artifact@0123456789abcdef0123456789abcdef01234567
      - uses: ./local
      - uses: docker://alpine:3
      - uses: owner/tool/sub@main
      # - uses: actions/old@v1
      - run: echo uses: nothing@v1
`

func TestScan(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, ".github", "workflows", "ci.yml"), workflow)
	write(t, filepath.Join(root, ".github", "workflows", "notes.txt"), "uses: a/b@v1")
	write(t, filepath.Join(root, ".github", "actions", "mine", "action.yaml"), "runs:\n  steps:\n    - uses: actions/checkout@v4\n")

	uses, skipped, err := Scan(filepath.Join(root, ".github"))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, u := range uses {
		got = append(got, u.Action+"@"+u.Version)
	}
	want := []string{"actions/checkout@v4", "actions/checkout@v3", "actions/setup-node@v3.1.0", "actions/cache@v3.0.1"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("want %v got %v", want, got)
	}
	if len(uses) != 4 {
		t.Errorf("want 4 uses, got %d: %+v", len(uses), uses)
	}
	if len(skipped) != 2 {
		t.Fatalf("want 2 skipped, got %+v", skipped)
	}
}

func TestApplyChangesOnlyTheChosenLines(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, ".github", "workflows", "ci.yml")
	write(t, path, strings.ReplaceAll(workflow, "\n", "\r\n"))
	uses, _, err := Scan(filepath.Join(root, ".github"))
	if err != nil {
		t.Fatal(err)
	}
	var changes []Change
	for _, u := range uses {
		switch u.Action {
		case "actions/checkout":
			changes = append(changes, Change{Use: u, NewRef: "v4", NewVersion: "v4"})
		case "actions/setup-node":
			changes = append(changes, Change{Use: u, NewRef: "v4.0.2", NewVersion: "v4.0.2"})
		case "actions/cache":
			changes = append(changes, Change{Use: u, NewRef: "fedcba9876543210fedcba9876543210fedcba98", NewVersion: "v4.1.0"})
		}
	}
	if err := Apply(changes); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	want := strings.NewReplacer(
		"actions/checkout@v3", "actions/checkout@v4",
		`"actions/setup-node@v3.1.0"  # keep me`, `"actions/setup-node@v4.0.2"  # keep me`,
		"0123456789abcdef0123456789abcdef01234567 # v3.0.1 pinned", "fedcba9876543210fedcba9876543210fedcba98 # v4.1.0 pinned",
	).Replace(workflow)
	want = strings.ReplaceAll(want, "\n", "\r\n")
	if string(data) != want {
		t.Fatalf("got:\n%s\nwant:\n%s", data, want)
	}
}

func TestApplyRefusesAStaleScan(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, ".github", "workflows", "ci.yml")
	write(t, path, "steps:\n  - uses: actions/checkout@v3\n")
	uses, _, _ := Scan(filepath.Join(root, ".github"))
	write(t, path, "steps:\n  - uses: actions/checkout@v2\n")
	if err := Apply([]Change{{Use: uses[0], NewRef: "v4", NewVersion: "v4"}}); err == nil {
		t.Fatal("expected an error")
	}
	if data, _ := os.ReadFile(path); !strings.Contains(string(data), "@v2") {
		t.Fatalf("file was modified: %s", data)
	}
}

func TestApplyKeepsTheWhitespaceAroundWhatItChanges(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, ".github", "workflows", "ci.yml")
	original := "steps:\n" +
		"  -   uses:   actions/checkout@v3      #    aligned   note  \n" +
		"  - uses: actions/cache@0123456789abcdef0123456789abcdef01234567   #   v3.0.1    stays pinned\t\n" +
		"  - uses: actions/setup-go@v5\t# tab before comment\n"
	write(t, path, original)
	uses, _, err := Scan(filepath.Join(root, ".github"))
	if err != nil {
		t.Fatal(err)
	}
	var changes []Change
	for _, u := range uses {
		ref, version := "v4", "v4"
		if u.IsSHA {
			ref, version = "fedcba9876543210fedcba9876543210fedcba98", "v4.1.0"
		}
		changes = append(changes, Change{Use: u, NewRef: ref, NewVersion: version})
	}
	if err := Apply(changes); err != nil {
		t.Fatal(err)
	}
	want := "steps:\n" +
		"  -   uses:   actions/checkout@v4      #    aligned   note  \n" +
		"  - uses: actions/cache@fedcba9876543210fedcba9876543210fedcba98   #   v4.1.0    stays pinned\t\n" +
		"  - uses: actions/setup-go@v4\t# tab before comment\n"
	if data, _ := os.ReadFile(path); string(data) != want {
		t.Fatalf("got:\n%q\nwant:\n%q", data, want)
	}
}

func TestApplyUsesTheLineAsItIsNowNotAsItWasScanned(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, ".github", "workflows", "ci.yml")
	write(t, path, "steps:\n  - uses: actions/checkout@v3 # a\n")
	uses, _, _ := Scan(filepath.Join(root, ".github"))
	write(t, path, "steps:\n  -    uses: actions/checkout@v3     # a\n")
	if err := Apply([]Change{{Use: uses[0], NewRef: "v4", NewVersion: "v4"}}); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); string(data) != "steps:\n  -    uses: actions/checkout@v4     # a\n" {
		t.Fatalf("got %q", data)
	}
}

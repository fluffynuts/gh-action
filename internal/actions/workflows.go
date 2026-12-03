package actions

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// FindGithubDir returns the .github folder for the repository that start is
// in: start itself if it is a .github folder, else the closest one in start
// or any of its parents.
func FindGithubDir(start string) (string, error) {
	dir, err := filepath.Abs(start)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(dir)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s is not a folder", start)
	}
	if filepath.Base(dir) == ".github" {
		return dir, nil
	}
	for {
		candidate := filepath.Join(dir, ".github")
		if info, err := os.Stat(candidate); err == nil && info.IsDir() {
			return candidate, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("no .github folder found in %s or any of its parents", start)
		}
		dir = parent
	}
}

// Use is one `uses: owner/repo@ref` line.
type Use struct {
	File string
	// Line is the zero-based line number in File.
	Line int
	// Action is as written, with any sub-path: owner/repo/sub.
	Action string
	// Repo is owner/repo.
	Repo string
	// Ref is what follows the @.
	Ref string
	// Comment is the trailing comment, without the leading #.
	Comment string
	// IsSHA is true when Ref is a full commit SHA.
	IsSHA bool
	// Version is the version tag this use is pinned to: Ref, or for a SHA the
	// version named in the trailing comment. Empty when there is none.
	Version string

	// line is the original text (without its line ending), and the offsets
	// locate the ref and the trailing comment in it, so an edit changes only
	// those bytes and leaves the surrounding whitespace as the user wrote it.
	line         string
	refStart     int
	refEnd       int
	commentStart int
}

var (
	usesLine = regexp.MustCompile(`^(\s*(?:-\s+)?uses:\s*)(['"]?)([^\s'"#@]+)@([^\s'"#]+)['"]?(?:\s+#\s*(.*?))?\s*$`)
	shaRef   = regexp.MustCompile(`^[0-9a-fA-F]{40}$`)
)

// Skip is a uses line that was left alone, and why.
type Skip struct {
	File   string
	Line   int
	Action string
	Ref    string
	Reason string
}

// parseUseLine reads one line. skip is non-nil for a uses line that is
// recognised but left alone; both are nil for lines that aren't external uses.
func parseUseLine(file string, n int, line string) (use *Use, skip *Skip) {
	line = strings.TrimRight(line, "\r")
	idx := usesLine.FindStringSubmatchIndex(line)
	if idx == nil {
		return nil, nil
	}
	group := func(n int) string {
		if idx[2*n] < 0 {
			return ""
		}
		return line[idx[2*n]:idx[2*n+1]]
	}
	action, ref := group(3), group(4)
	if strings.HasPrefix(action, ".") || strings.HasPrefix(action, "docker:") || strings.Count(action, "/") < 1 {
		return nil, nil
	}
	repo := strings.Join(strings.SplitN(action, "/", 3)[:2], "/")
	u := &Use{
		File: file, Line: n, Action: action, Repo: repo, Ref: ref, Comment: group(5), IsSHA: shaRef.MatchString(ref),
		line: line, refStart: idx[8], refEnd: idx[9], commentStart: idx[10],
	}
	switch {
	case u.IsSHA:
		fields := strings.Fields(u.Comment)
		if len(fields) > 0 {
			if _, ok := ParseVersion(fields[0]); ok {
				u.Version = fields[0]
			}
		}
		if u.Version == "" {
			return nil, &Skip{file, n, action, ref, "pinned to a commit SHA with no version in a trailing comment"}
		}
	default:
		if _, ok := ParseVersion(ref); !ok {
			return nil, &Skip{file, n, action, ref, "not pinned to a version"}
		}
		u.Version = ref
	}
	return u, nil
}

// Scan reads every workflow and composite action under githubDir.
func Scan(githubDir string) (uses []Use, skipped []Skip, err error) {
	files, err := yamlFiles(githubDir)
	if err != nil {
		return nil, nil, err
	}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			return nil, nil, err
		}
		for i, line := range strings.Split(string(data), "\n") {
			u, s := parseUseLine(f, i, line)
			if u != nil {
				uses = append(uses, *u)
			}
			if s != nil {
				skipped = append(skipped, *s)
			}
		}
	}
	return uses, skipped, nil
}

func yamlFiles(githubDir string) ([]string, error) {
	var files []string
	for _, sub := range []string{"workflows", "actions"} {
		root := filepath.Join(githubDir, sub)
		if _, err := os.Stat(root); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			name := d.Name()
			isYaml := strings.HasSuffix(name, ".yml") || strings.HasSuffix(name, ".yaml")
			// Under workflows/ any yaml file is a workflow; under actions/ only the action definitions are.
			if sub == "actions" && name != "action.yml" && name != "action.yaml" {
				return nil
			}
			if isYaml {
				files = append(files, path)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	sort.Strings(files)
	return files, nil
}

// Change moves one use to a new ref.
type Change struct {
	Use    Use
	NewRef string
	// NewVersion is the version tag NewRef stands for; it replaces the
	// version in the trailing comment of a SHA pin.
	NewVersion string
}

func (c Change) render() string {
	u := c.Use
	line := u.line
	// The comment comes later in the line than the ref, so it is edited first and the ref's offsets stay valid.
	if u.IsSHA && u.commentStart >= 0 {
		if at := strings.Index(u.Comment, u.Version); at >= 0 {
			start := u.commentStart + at
			line = line[:start] + c.NewVersion + line[start+len(u.Version):]
		}
	}
	return line[:u.refStart] + c.NewRef + line[u.refEnd:]
}

// Apply rewrites the files in place, touching only the changed lines. A line
// that no longer reads as it did when scanned is an error, and nothing in
// that file is written.
func Apply(changes []Change) error {
	byFile := map[string][]Change{}
	for _, c := range changes {
		byFile[c.Use.File] = append(byFile[c.Use.File], c)
	}
	files := make([]string, 0, len(byFile))
	for f := range byFile {
		files = append(files, f)
	}
	sort.Strings(files)
	var errs []error
	for _, f := range files {
		if err := applyToFile(f, byFile[f]); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func applyToFile(path string, changes []Change) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	lines := strings.Split(string(data), "\n")
	for _, c := range changes {
		if c.Use.Line >= len(lines) {
			return fmt.Errorf("%s changed since it was read; not touched", path)
		}
		old := lines[c.Use.Line]
		u, _ := parseUseLine(path, c.Use.Line, old)
		if u == nil || u.Action != c.Use.Action || u.Ref != c.Use.Ref {
			return fmt.Errorf("%s changed since it was read; not touched", path)
		}
		cr := ""
		if strings.HasSuffix(old, "\r") {
			cr = "\r"
		}
		c.Use = *u
		lines[c.Use.Line] = c.render() + cr
	}
	return os.WriteFile(path, []byte(strings.Join(lines, "\n")), info.Mode().Perm())
}

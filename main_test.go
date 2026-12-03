package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/fluffynuts/gh-action/internal/actions"
)

type fakeClient struct {
	tags map[string][]actions.Tag
	desc map[string]string
}

func (f fakeClient) Tags(_ context.Context, repo string) ([]actions.Tag, error) {
	t, ok := f.tags[repo]
	if !ok {
		return nil, fmt.Errorf("no such repo %s", repo)
	}
	return t, nil
}

func (f fakeClient) Description(_ context.Context, repo string) (string, error) {
	return f.desc[repo], nil
}

func tagsOf(names ...string) []actions.Tag {
	var out []actions.Tag
	for _, n := range names {
		out = append(out, actions.Tag{Name: n, Commit: "sha-of-" + n})
	}
	return out
}

func TestActionRepo(t *testing.T) {
	for in, want := range map[string]string{
		"checkout":             "actions/checkout",
		"actions/checkout":     "actions/checkout",
		"foo/bar":              "foo/bar",
		"foo/bar/sub":          "foo/bar",
		"actions/checkout@v4":  "actions/checkout",
		"github/codeql-action": "github/codeql-action",
	} {
		got, err := actionRepo(in)
		if err != nil || got != want {
			t.Errorf("%q: got %q, %v want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "/", "foo/"} {
		if _, err := actionRepo(bad); err == nil {
			t.Errorf("%q: expected an error", bad)
		}
	}
}

func TestShowListsTenNewestWithDescriptionHeader(t *testing.T) {
	var names []string
	for i := 1; i <= 15; i++ {
		names = append(names, fmt.Sprintf("v%d.0.0", i), fmt.Sprintf("v%d", i))
	}
	names = append(names, "main")
	client := fakeClient{tags: map[string][]actions.Tag{"actions/checkout": tagsOf(names...)}, desc: map[string]string{"actions/checkout": "Check out a repo"}}
	var out, errOut bytes.Buffer
	if code := runShow(context.Background(), client, "checkout", &out, &errOut); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
	if lines[0] != "actions/checkout - Check out a repo" {
		t.Fatalf("header: %q", lines[0])
	}
	if len(lines) != 11 || lines[1] != "  v15.0.0" || lines[10] != "  v6.0.0" {
		t.Fatalf("unexpected output:\n%s", out.String())
	}
}

func TestShowUnknownRepoFails(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := runShow(context.Background(), fakeClient{}, "nobody/nothing", &out, &errOut); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(errOut.String(), "nobody/nothing") {
		t.Fatalf("stderr: %s", errOut.String())
	}
}

func writeRepo(t *testing.T) (root, workflow string) {
	t.Helper()
	root = t.TempDir()
	workflow = filepath.Join(root, ".github", "workflows", "ci.yml")
	if err := os.MkdirAll(filepath.Dir(workflow), 0o755); err != nil {
		t.Fatal(err)
	}
	content := `steps:
  - uses: actions/checkout@v3
  - uses: actions/setup-node@v4
  - uses: actions/cache@0123456789abcdef0123456789abcdef01234567 # v3.0.1
  - uses: broken/repo@v1
`
	if err := os.WriteFile(workflow, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	return root, workflow
}

var upgradeClient = fakeClient{tags: map[string][]actions.Tag{
	"actions/checkout":   tagsOf("v3", "v3.1.0", "v4", "v4.2.1"),
	"actions/setup-node": tagsOf("v4", "v4.0.2"),
	"actions/cache":      tagsOf("v3.0.1", "v4.1.0"),
}}

func TestUpgradeForceFromSubfolderUpgradesEverythingAvailable(t *testing.T) {
	root, workflow := writeRepo(t)
	var out, errOut bytes.Buffer
	code := runUpgrade(context.Background(), upgradeClient, upgradeOptions{force: true, path: filepath.Join(root, "src")}, false, strings.NewReader(""), &out, &errOut)
	if code != 1 {
		t.Fatalf("a failed lookup should make the exit code non-zero, got %d", code)
	}
	if !strings.Contains(errOut.String(), "broken/repo") {
		t.Errorf("the failed lookup should be reported: %s", errOut.String())
	}
	data, _ := os.ReadFile(workflow)
	want := `steps:
  - uses: actions/checkout@v4
  - uses: actions/setup-node@v4
  - uses: actions/cache@sha-of-v4.1.0 # v4.1.0
  - uses: broken/repo@v1
`
	if string(data) != want {
		t.Fatalf("workflow:\n%s\nwant:\n%s\noutput:\n%s", data, want, out.String())
	}
	for _, s := range []string{"[x] actions/cache", "v3 → v4 (major)", "(SHA)"} {
		if !strings.Contains(out.String(), s) {
			t.Errorf("output lacks %q:\n%s", s, out.String())
		}
	}
}

func TestUpgradeNonInteractiveAsksOnce(t *testing.T) {
	for answer, wantChanged := range map[string]bool{"\n": true, "y\n": true, "n\n": false, "": false} {
		root, workflow := writeRepo(t)
		before, _ := os.ReadFile(workflow)
		var out bytes.Buffer
		runUpgrade(context.Background(), upgradeClient, upgradeOptions{path: root}, false, strings.NewReader(answer), &out, &bytes.Buffer{})
		after, _ := os.ReadFile(workflow)
		if changed := string(before) != string(after); changed != wantChanged {
			t.Errorf("answer %q: changed=%v want %v", answer, changed, wantChanged)
		}
		if !strings.Contains(out.String(), "Upgrade all? [Y/n]") {
			t.Errorf("no prompt in %q", out.String())
		}
	}
}

func TestUpgradeSaysNothingToDo(t *testing.T) {
	root := t.TempDir()
	wf := filepath.Join(root, ".github", "workflows", "ci.yml")
	os.MkdirAll(filepath.Dir(wf), 0o755)
	os.WriteFile(wf, []byte("steps:\n  - uses: actions/checkout@v4\n"), 0o644)
	var out bytes.Buffer
	code := runUpgrade(context.Background(), upgradeClient, upgradeOptions{force: true, path: root}, false, strings.NewReader(""), &out, &bytes.Buffer{})
	if code != 0 || !strings.Contains(strings.ToLower(out.String()), "nothing to do") {
		t.Fatalf("exit %d: %s", code, out.String())
	}
}

func TestRepositoryRootIsReportedWhateverThePathGiven(t *testing.T) {
	root, _ := writeRepo(t)
	root, _ = filepath.EvalSymlinks(root)
	for _, start := range []string{root, filepath.Join(root, "src"), filepath.Join(root, ".github")} {
		var errOut bytes.Buffer
		runStatus(context.Background(), upgradeClient, start, false, false, &bytes.Buffer{}, &errOut)
		if !strings.HasPrefix(errOut.String(), "repository: "+root+"\n") {
			t.Errorf("from %s: stderr %q", start, errOut.String())
		}
	}
	var errOut bytes.Buffer
	runUpgrade(context.Background(), upgradeClient, upgradeOptions{force: true, path: filepath.Join(root, "src")}, false, strings.NewReader(""), &bytes.Buffer{}, &errOut)
	if !strings.HasPrefix(errOut.String(), "repository: "+root+"\n") {
		t.Errorf("upgrade stderr %q", errOut.String())
	}
}

func TestUpgradeWithoutGithubFolderFails(t *testing.T) {
	var errOut bytes.Buffer
	code := runUpgrade(context.Background(), upgradeClient, upgradeOptions{path: t.TempDir()}, false, strings.NewReader(""), &bytes.Buffer{}, &errOut)
	if code != 1 || !strings.Contains(errOut.String(), ".github") {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
}

func TestParseUpgradeArgs(t *testing.T) {
	o, err := parseUpgradeArgs([]string{"-f", "/x"})
	if err != nil || !o.force || o.path != "/x" {
		t.Fatalf("%+v %v", o, err)
	}
	o, _ = parseUpgradeArgs(nil)
	if o.path != "." || o.force {
		t.Fatalf("%+v", o)
	}
	if _, err := parseUpgradeArgs([]string{"--bogus"}); err == nil {
		t.Error("expected error for unknown option")
	}
	if _, err := parseUpgradeArgs([]string{"a", "b"}); err == nil {
		t.Error("expected error for two paths")
	}
}

func TestNewerVersion(t *testing.T) {
	for _, c := range []struct {
		latest, running string
		want            bool
	}{
		{"1.0.57", "1.0.56", true},
		{"1.0.57", "1.0.57", false},
		{"1.0.9", "1.0.10", false},
		{"1.1.1", "1.0.99", true},
		{"1.0.1", "1.0", true},
		{"1.0.1", "", true},
	} {
		if got := newerVersion(c.latest, c.running); got != c.want {
			t.Errorf("%+v: got %v", c, got)
		}
	}
}

func TestVerifyChecksum(t *testing.T) {
	data := []byte("zip")
	sum := sha256.Sum256(data)
	sums := hex.EncodeToString(sum[:]) + "  a.zip\n"
	if err := verifyChecksum("a.zip", data, sums); err != nil {
		t.Error(err)
	}
	if err := verifyChecksum("a.zip", []byte("other"), sums); err == nil {
		t.Error("expected mismatch")
	}
	if err := verifyChecksum("b.zip", data, sums); err == nil {
		t.Error("expected missing entry")
	}
}

func makeZip(t *testing.T, path string, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		h := &zip.FileHeader{Name: name, Method: zip.Deflate}
		h.SetMode(0o755)
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(body))
	}
	zw.Close()
	if path != "" {
		os.WriteFile(path, buf.Bytes(), 0o644)
	}
	return buf.Bytes()
}

func TestUnzipRefusesEscapingEntries(t *testing.T) {
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "evil.zip")
	makeZip(t, zipPath, map[string]string{"../escaped.txt": "x"})
	if err := unzip(zipPath, filepath.Join(dir, "out")); err == nil {
		t.Fatal("expected an error")
	}
	if _, err := os.Stat(filepath.Join(dir, "escaped.txt")); err == nil {
		t.Fatal("file escaped")
	}
}

// probeSource is the stand-in for a downloaded gh-action: a real executable
// on every OS, where a shell script would not run on Windows. It records the
// arguments it was given, or with --wait stays running until stdin closes.
const probeSource = `package main

import (
	"io"
	"os"
	"strings"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "--wait" {
		os.Stdout.WriteString("ready\n")
		io.Copy(io.Discard, os.Stdin)
		return
	}
	os.WriteFile(os.Getenv("GH_ACTION_TEST_MARKER"), []byte(strings.Join(os.Args[1:], " ")), 0o644)
}
`

func buildProbe(t *testing.T) []byte {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(probeSource), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module probe\n\ngo 1.21\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, exeName())
	cmd := exec.Command("go", "build", "-o", exe, ".")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building the stand-in binary: %v\n%s", err, out)
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// The release flow end to end against a stand-in releases page: --upgrade
// must download, verify and unpack the zip, run the unpacked binary with
// --install, and leave nothing behind in the temp folder.
func TestSelfUpgradeRunsInstallFromTheDownloadAndCleansUp(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "installed-with")
	asset := assetName()
	zipData := makeZip(t, "", map[string]string{"gh-action-9.9.9-x/" + exeName(): string(buildProbe(t))})
	sum := sha256.Sum256(zipData)
	sums := hex.EncodeToString(sum[:]) + "  " + asset + "\n"

	mux := http.NewServeMux()
	mux.HandleFunc("/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/owner/repo/releases/tag/v9.9.9", http.StatusFound)
	})
	mux.HandleFunc("/releases/download/v9.9.9/"+asset, func(w http.ResponseWriter, r *http.Request) { w.Write(zipData) })
	mux.HandleFunc("/releases/download/v9.9.9/SHA256SUMS", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, sums) })
	srv := httptest.NewServer(mux)
	defer srv.Close()

	tmp := t.TempDir()
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, tmp)
	}
	t.Setenv("GH_ACTION_RELEASES", srv.URL+"/releases")
	t.Setenv("GH_ACTION_TEST_MARKER", marker)

	var out, errOut bytes.Buffer
	if code := upgradeSelf(&out, &errOut); code != 0 {
		t.Fatalf("exit %d\n%s\n%s", code, out.String(), errOut.String())
	}
	got, err := os.ReadFile(marker)
	if err != nil || strings.TrimSpace(string(got)) != "--install" {
		t.Fatalf("the unpacked binary was not run with --install: %q %v", got, err)
	}
	if left, _ := filepath.Glob(filepath.Join(tmp, "gh-action-upgrade-*")); len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
}

// On Windows a running .exe can't be overwritten, only renamed, which is what
// copyExecutable does there; on other systems a rename over it just works.
// Either way the install must succeed while the old binary is running.
func TestInstallReplacesABinaryThatIsRunning(t *testing.T) {
	probe := buildProbe(t)
	dest := filepath.Join(t.TempDir(), "bin", exeName())
	os.MkdirAll(filepath.Dir(dest), 0o755)
	if err := os.WriteFile(dest, probe, 0o755); err != nil {
		t.Fatal(err)
	}
	running := exec.Command(dest, "--wait")
	stdin, err := running.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := running.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := running.Start(); err != nil {
		t.Fatal(err)
	}
	if line, err := bufio.NewReader(stdout).ReadString('\n'); err != nil || line != "ready\n" {
		t.Fatalf("the stand-in binary never said it was running: %q %v", line, err)
	}
	defer func() {
		stdin.Close()
		running.Wait()
	}()

	replacement := filepath.Join(t.TempDir(), exeName())
	newContents := append(append([]byte{}, probe...), []byte("newer")...)
	if err := os.WriteFile(replacement, newContents, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := copyExecutable(replacement, dest); err != nil {
		t.Fatalf("replacing a running binary: %v", err)
	}
	if got, _ := os.ReadFile(dest); !bytes.Equal(got, newContents) {
		t.Fatal("the installed binary was not replaced")
	}
}

func TestSelfUpgradeSaysWhenAlreadyLatest(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/o/r/releases/tag/v1.0.5", http.StatusFound)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	t.Setenv("GH_ACTION_RELEASES", srv.URL+"/releases")
	oldV, oldB := Version, Build
	Version, Build = "1.0", "5"
	defer func() { Version, Build = oldV, oldB }()
	var out bytes.Buffer
	if code := upgradeSelf(&out, &bytes.Buffer{}); code != 0 || !strings.Contains(out.String(), "is the latest") {
		t.Fatalf("exit %d: %s", code, out.String())
	}
}

func TestInstallCopiesBinaryAndIsIdempotent(t *testing.T) {
	stubUserPath(t)
	src := filepath.Join(t.TempDir(), "gh-action")
	os.WriteFile(src, []byte("binary"), 0o755)
	dest := filepath.Join(t.TempDir(), "nested", "bin", "gh-action")
	var out, errOut bytes.Buffer
	if code := installTo(src, dest, &out, &errOut); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	if got, _ := os.ReadFile(dest); string(got) != "binary" {
		t.Fatalf("dest holds %q", got)
	}
	if runtime.GOOS != "windows" {
		if info, _ := os.Stat(dest); info.Mode()&0o111 == 0 {
			t.Error("not executable")
		}
	}
	os.WriteFile(src, []byte("newer"), 0o755)
	if code := installTo(src, dest, &out, &errOut); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if got, _ := os.ReadFile(dest); string(got) != "newer" {
		t.Fatalf("not overwritten: %q", got)
	}
	if errOut.Len() == 0 {
		t.Errorf("expected a PATH warning")
	}
}

func TestInstallDoesNotWarnWhenOnPath(t *testing.T) {
	stubUserPath(t)
	src := filepath.Join(t.TempDir(), "gh-action")
	os.WriteFile(src, []byte("binary"), 0o755)
	dir := t.TempDir()
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	var errOut bytes.Buffer
	installTo(src, filepath.Join(dir, "gh-action"), &bytes.Buffer{}, &errOut)
	if errOut.Len() != 0 {
		t.Fatalf("unexpected warning: %s", errOut.String())
	}
}

func stubUserPath(t *testing.T) {
	old := addToUserPathFn
	addToUserPathFn = func(string) (bool, error) { return true, nil }
	t.Cleanup(func() { addToUserPathFn = old })
}

func TestVersionString(t *testing.T) {
	oldV, oldB, oldC, oldT := Version, Build, Commit, BuiltAt
	defer func() { Version, Build, Commit, BuiltAt = oldV, oldB, oldC, oldT }()
	Version, Build, Commit, BuiltAt = "1.0", "42", "abc1234", "2026-12-03T10:00:00Z"
	if got, want := versionString(), "gh-action 1.0.42 (abc1234 built at 2026-12-03T10:00:00Z)"; got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

// Built binary against a fake GitHub API: the real flag handling, exit codes
// and output, which the unit tests above only reach through functions.
func TestBinaryEndToEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/actions/checkout/tags":
			fmt.Fprint(w, `[{"name":"v4.2.1","commit":{"sha":"a"}},{"name":"v4","commit":{"sha":"a"}},{"name":"v3.1.0","commit":{"sha":"b"}}]`)
		case "/repos/actions/checkout/contents/action.yml":
			fmt.Fprint(w, "description: Check out a repo\n")
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()

	bin := filepath.Join(t.TempDir(), exeName())
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	runBin := func(dir string, args ...string) (string, int) {
		cmd := exec.Command(bin, args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GH_ACTION_API_URL="+api.URL, "GITHUB_TOKEN=x")
		out, err := cmd.CombinedOutput()
		code := 0
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		return string(out), code
	}

	out, code := runBin(t.TempDir(), "show", "checkout")
	if code != 0 || out != "actions/checkout - Check out a repo\n  v4.2.1\n  v3.1.0\n" {
		t.Fatalf("show: exit %d\n%s", code, out)
	}

	root := t.TempDir()
	wf := filepath.Join(root, ".github", "workflows", "ci.yml")
	os.MkdirAll(filepath.Dir(wf), 0o755)
	os.WriteFile(wf, []byte("steps:\n  - uses: actions/checkout@v3\n"), 0o644)
	os.MkdirAll(filepath.Join(root, "src"), 0o755)
	out, code = runBin(filepath.Join(root, "src"), "upgrade", "-f")
	if code != 0 {
		t.Fatalf("upgrade: exit %d\n%s", code, out)
	}
	if data, _ := os.ReadFile(wf); string(data) != "steps:\n  - uses: actions/checkout@v4\n" {
		t.Fatalf("workflow not upgraded: %s\n%s", data, out)
	}
	os.WriteFile(wf, []byte("steps:\n  - uses: actions/checkout@v3\n"), 0o644)
	if out, code = runBin(root, "verify"); code != 2 || !strings.Contains(out, "v3 (v4)") {
		t.Fatalf("verify: exit %d\n%s", code, out)
	}
	if out, code = runBin(root, "status"); code != 0 {
		t.Fatalf("status: exit %d\n%s", code, out)
	}
	os.WriteFile(wf, []byte("steps:\n  - uses: actions/checkout@v4\n"), 0o644)
	out, code = runBin(root, "upgrade", "-f")
	if code != 0 || !strings.Contains(out, "Nothing to do") {
		t.Fatalf("second upgrade: exit %d\n%s", code, out)
	}
	out, code = runBin(root, "--version")
	if code != 0 || !strings.HasPrefix(out, "gh-action ") {
		t.Fatalf("version: %d %s", code, out)
	}
}

func statusRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, ".github", "workflows")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "release.yml"), []byte("steps:\n  - uses: actions/checkout@v3\n  - uses: actions/setup-node@v4.0.2\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "test.yml"), []byte("steps:\n  - uses: actions/checkout@v4\n"), 0o644)
	return root
}

func TestStatusListsActionsPerFileAndAlwaysExitsZero(t *testing.T) {
	root := statusRepo(t)
	var out bytes.Buffer
	code := runStatus(context.Background(), upgradeClient, root, false, false, &out, &bytes.Buffer{})
	want := `release.yml
  - actions/checkout    v3 (v4)
  - actions/setup-node  v4.0.2
test.yml
  - actions/checkout    v4
`
	if code != 0 || out.String() != want {
		t.Fatalf("exit %d\n%s\nwant\n%s", code, out.String(), want)
	}
}

func TestStatusColoursCurrentGreenOrRedWithLatestGreen(t *testing.T) {
	root := statusRepo(t)
	var out bytes.Buffer
	runStatus(context.Background(), upgradeClient, root, false, true, &out, &bytes.Buffer{})
	for _, want := range []string{
		"\x1b[31mv3\x1b[0m (\x1b[32mv4\x1b[0m)",
		"\x1b[32mv4.0.2\x1b[0m",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in %q", want, out.String())
		}
	}
}

func TestVerifyExitsTwoOnlyWhenUpgradesAreAvailable(t *testing.T) {
	root := statusRepo(t)
	if code := runStatus(context.Background(), upgradeClient, root, true, false, &bytes.Buffer{}, &bytes.Buffer{}); code != 2 {
		t.Fatalf("with upgrades available: exit %d", code)
	}
	current := t.TempDir()
	wf := filepath.Join(current, ".github", "workflows", "ci.yml")
	os.MkdirAll(filepath.Dir(wf), 0o755)
	os.WriteFile(wf, []byte("steps:\n  - uses: actions/checkout@v4\n"), 0o644)
	if code := runStatus(context.Background(), upgradeClient, current, true, false, &bytes.Buffer{}, &bytes.Buffer{}); code != 0 {
		t.Fatalf("up to date: exit %d", code)
	}
}

func TestStatusAndVerifyWithFailedLookup(t *testing.T) {
	root := t.TempDir()
	wf := filepath.Join(root, ".github", "workflows", "ci.yml")
	os.MkdirAll(filepath.Dir(wf), 0o755)
	os.WriteFile(wf, []byte("steps:\n  - uses: broken/repo@v1\n"), 0o644)
	var out bytes.Buffer
	if code := runStatus(context.Background(), upgradeClient, root, false, false, &out, &bytes.Buffer{}); code != 0 {
		t.Fatalf("status exit %d", code)
	}
	if !strings.Contains(out.String(), "v1 (latest unknown)") {
		t.Fatalf("output: %s", out.String())
	}
	if code := runStatus(context.Background(), upgradeClient, root, true, false, &bytes.Buffer{}, &bytes.Buffer{}); code != 1 {
		t.Fatalf("verify exit %d", code)
	}
}

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestRemoteURL(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	gitIn(t, dir, "init", "-q")
	if got := remoteURL(dir); got != "" {
		t.Errorf("no remotes: got %q", got)
	}
	gitIn(t, dir, "remote", "add", "upstream", "https://github.com/a/upstream.git")
	if got := remoteURL(dir); got != "https://github.com/a/upstream" {
		t.Errorf("single remote: got %q", got)
	}
	gitIn(t, dir, "remote", "add", "fork", "https://github.com/a/fork.git")
	if got := remoteURL(dir); got != "https://github.com/a/upstream" {
		t.Errorf("first listed when no origin: got %q", got)
	}
	gitIn(t, dir, "remote", "add", "origin", "git@github.com:fluffynuts/gh-action.git")
	if got := remoteURL(dir); got != "https://github.com/fluffynuts/gh-action" {
		t.Errorf("origin preferred: got %q", got)
	}
}

func TestBrowsableURL(t *testing.T) {
	for in, want := range map[string]string{
		"git@github.com:fluffynuts/gh-action.git": "https://github.com/fluffynuts/gh-action",
		"github.com:fluffynuts/gh-action":         "https://github.com/fluffynuts/gh-action",
		"ssh://git@github.com/a/b.git":            "https://github.com/a/b",
		"ssh://git@host.example:2222/a/b.git":     "https://host.example/a/b",
		"git://github.com/a/b.git":                "https://github.com/a/b",
		"https://github.com/a/b.git":              "https://github.com/a/b",
		"https://user:secret@github.com/a/b.git":  "https://github.com/a/b",
		"https://token@github.com/a/b":            "https://github.com/a/b",
		"/local/path/repo.git":                    "/local/path/repo.git",
		"../sibling":                              "../sibling",
	} {
		if got := browsableURL(in); got != want {
			t.Errorf("%s: got %s want %s", in, got, want)
		}
	}
}

func TestRepositoryLineIncludesRemote(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	root, _ = filepath.EvalSymlinks(root)
	os.MkdirAll(filepath.Join(root, ".github"), 0o755)
	gitIn(t, root, "init", "-q")
	if got := describeRepository(filepath.Join(root, ".github")); got != "repository: "+root {
		t.Errorf("no remote: %q", got)
	}
	gitIn(t, root, "remote", "add", "origin", "https://github.com/a/b.git")
	if got := describeRepository(filepath.Join(root, ".github")); got != "repository: "+root+" (https://github.com/a/b)" {
		t.Errorf("with remote: %q", got)
	}
}

func TestStatusExitsOneForARealErrorAndZeroForAnyOutput(t *testing.T) {
	ctx := context.Background()
	for _, verify := range []bool{false, true} {
		var out, errOut bytes.Buffer
		if code := runStatus(ctx, upgradeClient, t.TempDir(), verify, false, &out, &errOut); code != 1 || out.Len() != 0 {
			t.Errorf("verify=%v, no .github folder: exit %d, stdout %q", verify, code, out.String())
		}
	}

	empty := t.TempDir()
	os.MkdirAll(filepath.Join(empty, ".github", "workflows"), 0o755)
	var out bytes.Buffer
	if code := runStatus(ctx, upgradeClient, empty, false, false, &out, &bytes.Buffer{}); code != 0 || !strings.Contains(out.String(), "No versioned actions") {
		t.Errorf("a repo with nothing to list is a valid result: exit %d, %q", code, out.String())
	}

	root := statusRepo(t)
	if code := runStatus(ctx, upgradeClient, root, false, false, &bytes.Buffer{}, &bytes.Buffer{}); code != 0 {
		t.Errorf("status with upgrades available: exit %d", code)
	}
}

func TestStatusExitsOneWhenAWorkflowCannotBeRead(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a file that this user can't read")
	}
	root := statusRepo(t)
	unreadable := filepath.Join(root, ".github", "workflows", "release.yml")
	if err := os.Chmod(unreadable, 0); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(unreadable, 0o644)
	var out, errOut bytes.Buffer
	if code := runStatus(context.Background(), upgradeClient, root, false, false, &out, &errOut); code != 1 {
		t.Fatalf("exit %d, stderr %q", code, errOut.String())
	}
}

const (
	oldCommit = "0000000000000000000000000000000000000001"
	newCommit = "0000000000000000000000000000000000000002"
)

func staleFloatingPinRepo(t *testing.T) (root, workflow string) {
	t.Helper()
	root = t.TempDir()
	workflow = filepath.Join(root, ".github", "workflows", "ci.yml")
	os.MkdirAll(filepath.Dir(workflow), 0o755)
	os.WriteFile(workflow, []byte("steps:\n  - uses: actions/checkout@"+oldCommit+"   # v4 pinned\n"), 0o644)
	return root, workflow
}

var movedTagClient = fakeClient{tags: map[string][]actions.Tag{
	"actions/checkout": {{Name: "v4", Commit: newCommit}, {Name: "v4.2.1", Commit: newCommit}, {Name: "v4.2.0", Commit: oldCommit}},
}}

func TestUpgradeRefreshesAStaleSHAPinKeepingItsVersion(t *testing.T) {
	root, workflow := staleFloatingPinRepo(t)
	var out bytes.Buffer
	if code := runUpgrade(context.Background(), movedTagClient, upgradeOptions{force: true, path: root}, false, strings.NewReader(""), &out, &bytes.Buffer{}); code != 0 {
		t.Fatalf("exit %d\n%s", code, out.String())
	}
	data, _ := os.ReadFile(workflow)
	if want := "steps:\n  - uses: actions/checkout@" + newCommit + "   # v4 pinned\n"; string(data) != want {
		t.Fatalf("got %q want %q", data, want)
	}
	if !strings.Contains(out.String(), "v4 → v4 (new commit)") {
		t.Fatalf("the list should say it is a new commit of the same version:\n%s", out.String())
	}
}

func TestStatusAndVerifyReportAStaleSHAPinAsAnUpgrade(t *testing.T) {
	root, _ := staleFloatingPinRepo(t)
	var out bytes.Buffer
	if code := runStatus(context.Background(), movedTagClient, root, true, false, &out, &bytes.Buffer{}); code != 2 {
		t.Fatalf("verify: exit %d", code)
	}
	if !strings.Contains(out.String(), "v4 (new commit)") {
		t.Fatalf("status output: %q", out.String())
	}
	var coloured bytes.Buffer
	runStatus(context.Background(), movedTagClient, root, false, true, &coloured, &bytes.Buffer{})
	if !strings.Contains(coloured.String(), "\x1b[31mv4\x1b[0m (\x1b[32mnew commit\x1b[0m)") {
		t.Fatalf("colours: %q", coloured.String())
	}
}

func TestAnUpToDateSHAPinIsNotReported(t *testing.T) {
	root, workflow := staleFloatingPinRepo(t)
	os.WriteFile(workflow, []byte("steps:\n  - uses: actions/checkout@"+newCommit+" # v4\n"), 0o644)
	if code := runStatus(context.Background(), movedTagClient, root, true, false, &bytes.Buffer{}, &bytes.Buffer{}); code != 0 {
		t.Fatalf("verify: exit %d", code)
	}
}

package main

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const defaultReleases = "https://github.com/fluffynuts/gh-action/releases"

// releasesPage is gh-action's GitHub releases page, or GH_ACTION_RELEASES
// when set (the install scripts honour it too; tests point it at a stand-in).
func releasesPage() string {
	if v := os.Getenv("GH_ACTION_RELEASES"); v != "" {
		return strings.TrimRight(v, "/")
	}
	return defaultReleases
}

func assetName() string {
	osName := runtime.GOOS
	if osName == "darwin" {
		osName = "macos"
	}
	return fmt.Sprintf("gh-action-%s-%s.zip", osName, runtime.GOARCH)
}

// upgradeSelf downloads the latest release's zip for this machine, checks it
// against the release's SHA256SUMS, unpacks it into a temporary folder and
// runs the binary inside with --install, which puts it in ~/.local/bin. The
// download and the unpacked folder are removed afterwards.
func upgradeSelf(stdout, stderr io.Writer) int {
	releases := releasesPage()
	tag, err := latestTag(releases)
	if err != nil {
		fmt.Fprintln(stderr, "gh-action:", err)
		return 1
	}
	latest, running := strings.TrimPrefix(tag, "v"), fullVersion()
	if !newerVersion(latest, running) {
		fmt.Fprintln(stdout, "gh-action "+running+" is the latest")
		return 0
	}
	if running == "" {
		running = "dev"
	}
	fmt.Fprintf(stdout, "Upgrading gh-action %s to %s\n", running, latest)

	// Everything comes from the one tag, so a release published mid-upgrade can't mix versions.
	base := releases + "/download/" + tag
	asset := assetName()
	fmt.Fprintln(stdout, "Downloading "+base+"/"+asset)
	zipData, err := httpGet(base + "/" + asset)
	if err != nil {
		fmt.Fprintln(stderr, "gh-action:", err)
		return 1
	}
	sums, err := httpGet(base + "/SHA256SUMS")
	if err != nil {
		fmt.Fprintln(stderr, "gh-action:", err)
		return 1
	}
	if err := verifyChecksum(asset, zipData, string(sums)); err != nil {
		fmt.Fprintln(stderr, "gh-action:", err)
		return 1
	}

	work, err := os.MkdirTemp("", "gh-action-upgrade-*")
	if err != nil {
		fmt.Fprintln(stderr, "gh-action:", err)
		return 1
	}
	defer os.RemoveAll(work)
	zipPath := filepath.Join(work, asset)
	if err := os.WriteFile(zipPath, zipData, 0o644); err != nil {
		fmt.Fprintln(stderr, "gh-action:", err)
		return 1
	}
	unpacked := filepath.Join(work, "unpacked")
	if err := unzip(zipPath, unpacked); err != nil {
		fmt.Fprintln(stderr, "gh-action:", err)
		return 1
	}
	exe, err := findBinary(unpacked, exeName())
	if err != nil {
		fmt.Fprintln(stderr, "gh-action:", err)
		return 1
	}
	cmd := exec.Command(exe, "--install")
	cmd.Stdout, cmd.Stderr, cmd.Stdin = stdout, stderr, os.Stdin
	if err := cmd.Run(); err != nil {
		fmt.Fprintln(stderr, "gh-action: the new version's --install failed:", err)
		return 1
	}
	return 0
}

// latestTag returns the latest release's tag ("v1.0.57"), read from where
// <releases>/latest redirects to. That avoids GitHub's API, which limits
// anonymous callers to 60 requests an hour.
func latestTag(releases string) (string, error) {
	client := http.Client{
		Timeout: 30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Get(releases + "/latest")
	if err != nil {
		return "", fmt.Errorf("asking GitHub for the latest release: %w", err)
	}
	resp.Body.Close()
	loc := resp.Header.Get("Location")
	if resp.StatusCode < 300 || resp.StatusCode >= 400 || !strings.Contains(loc, "/releases/tag/") {
		return "", fmt.Errorf("asking GitHub for the latest release: got %s, not a redirect to a release", resp.Status)
	}
	tag := path.Base(loc)
	if tag == "" || tag == "tag" {
		return "", fmt.Errorf("asking GitHub for the latest release: can't read a tag from %s", loc)
	}
	return tag, nil
}

// newerVersion reports whether release version latest ("1.0.57") is newer
// than running. A part running lacks sorts below any real one, so a local
// build ("1.0", or "") is older than every release.
func newerVersion(latest, running string) bool {
	l, r := versionParts(latest), versionParts(running)
	for i := 0; i < max(len(l), len(r)); i++ {
		if lv, rv := versionPart(l, i), versionPart(r, i); lv != rv {
			return lv > rv
		}
	}
	return false
}

func versionParts(v string) []int {
	if v == "" {
		return nil
	}
	var out []int
	for _, p := range strings.Split(v, ".") {
		n, err := strconv.Atoi(p)
		if err != nil {
			n = -1
		}
		out = append(out, n)
	}
	return out
}

func versionPart(parts []int, i int) int {
	if i < len(parts) {
		return parts[i]
	}
	return -1
}

func httpGet(url string) ([]byte, error) {
	client := http.Client{Timeout: 5 * time.Minute}
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	return io.ReadAll(resp.Body)
}

// verifyChecksum looks name up in sha256sum-format sums and compares.
func verifyChecksum(name string, data []byte, sums string) error {
	sum := sha256.Sum256(data)
	got := hex.EncodeToString(sum[:])
	for _, line := range strings.Split(sums, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && strings.TrimPrefix(fields[1], "*") == name {
			if strings.EqualFold(fields[0], got) {
				return nil
			}
			return fmt.Errorf("checksum mismatch for %s: expected %s, got %s", name, fields[0], got)
		}
	}
	return fmt.Errorf("%s is not listed in SHA256SUMS", name)
}

// unzip extracts the zip at src into dest, refusing entries that would land
// outside it.
func unzip(src, dest string) error {
	zr, err := zip.OpenReader(src)
	if err != nil {
		return err
	}
	defer zr.Close()
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	root := filepath.Clean(dest) + string(os.PathSeparator)
	for _, f := range zr.File {
		target := filepath.Join(dest, f.Name)
		if !strings.HasPrefix(target, root) {
			return fmt.Errorf("the zip holds %q, which is outside the folder it unpacks to", f.Name)
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := extractFile(f, target); err != nil {
			return err
		}
	}
	return nil
}

func extractFile(f *zip.File, target string) error {
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	mode := f.Mode().Perm() | 0o600
	out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, rc); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func findBinary(dir, name string) (string, error) {
	var found string
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && d.Name() == name && found == "" {
			found = p
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if found == "" {
		return "", fmt.Errorf("no %s found in the downloaded zip", name)
	}
	if err := os.Chmod(found, 0o755); err != nil {
		return "", err
	}
	return found, nil
}

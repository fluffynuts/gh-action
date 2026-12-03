// Package actions finds the GitHub Actions a repository uses and works out
// which of them have newer versions.
package actions

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Version is a parsed action version tag: v4, v4.2, 4.2.1, v5.0.0-beta.1.
type Version struct {
	Raw        string
	Parts      []int
	HasV       bool
	Prerelease bool
	suffix     string
}

var versionPattern = regexp.MustCompile(`^(v?)(\d+(?:\.\d+){0,2})(-[0-9A-Za-z.\-]+)?$`)

// ParseVersion reads tag as a version. ok is false for tags that aren't
// versions (main, release/v1, nightly).
func ParseVersion(tag string) (v Version, ok bool) {
	m := versionPattern.FindStringSubmatch(tag)
	if m == nil {
		return Version{}, false
	}
	v = Version{Raw: tag, HasV: m[1] == "v", Prerelease: m[3] != "", suffix: strings.TrimPrefix(m[3], "-")}
	for _, p := range strings.Split(m[2], ".") {
		n, err := strconv.Atoi(p)
		if err != nil {
			return Version{}, false
		}
		v.Parts = append(v.Parts, n)
	}
	return v, true
}

// Precision is how many of major.minor.patch the tag spells out.
func (v Version) Precision() int { return len(v.Parts) }

// IsFloating reports whether the tag is a moving major or minor tag like v4.
func (v Version) IsFloating() bool { return len(v.Parts) < 3 }

// Major is the leading number.
func (v Version) Major() int { return v.Parts[0] }

// Compare orders versions, treating missing parts as zero, so v4 equals
// v4.0.0. A prerelease sorts below its release.
func (v Version) Compare(o Version) int {
	for i := 0; i < 3; i++ {
		a, b := v.part(i), o.part(i)
		if a != b {
			if a < b {
				return -1
			}
			return 1
		}
	}
	switch {
	case v.Prerelease && o.Prerelease:
		return compareSuffix(v.suffix, o.suffix)
	case v.Prerelease:
		return -1
	case o.Prerelease:
		return 1
	default:
		return 0
	}
}

// compareSuffix orders prerelease identifiers as semver does: numbers by
// value, anything else alphabetically, numbers before words.
func compareSuffix(a, b string) int {
	split := func(s string) []string {
		return strings.FieldsFunc(s, func(r rune) bool { return r == '.' || r == '-' })
	}
	as, bs := split(a), split(b)
	for i := 0; i < len(as) && i < len(bs); i++ {
		an, aerr := strconv.Atoi(as[i])
		bn, berr := strconv.Atoi(bs[i])
		switch {
		case aerr == nil && berr == nil && an != bn:
			if an < bn {
				return -1
			}
			return 1
		case aerr == nil && berr != nil:
			return -1
		case aerr != nil && berr == nil:
			return 1
		case aerr != nil && berr != nil && as[i] != bs[i]:
			return strings.Compare(as[i], bs[i])
		}
	}
	return len(as) - len(bs)
}

func (v Version) part(i int) int {
	if i < len(v.Parts) {
		return v.Parts[i]
	}
	return 0
}

// Format renders the first precision parts in the style of v: with or
// without the leading "v".
func (v Version) Format(precision int) string {
	parts := make([]string, 0, precision)
	for i := 0; i < precision; i++ {
		parts = append(parts, strconv.Itoa(v.part(i)))
	}
	prefix := ""
	if v.HasV {
		prefix = "v"
	}
	return prefix + strings.Join(parts, ".")
}

// Tag is a repository tag and the commit it points at.
type Tag struct {
	Name   string
	Commit string
}

// Release is a tag that parsed as a version.
type Release struct {
	Version Version
	Tag     Tag
}

// Releases keeps the tags that are versions, newest first. Prereleases are
// dropped unless includePrereleases.
func Releases(tags []Tag, includePrereleases bool) []Release {
	var out []Release
	for _, t := range tags {
		v, ok := ParseVersion(t.Name)
		if !ok || (v.Prerelease && !includePrereleases) {
			continue
		}
		out = append(out, Release{Version: v, Tag: t})
	}
	sort.SliceStable(out, func(i, j int) bool {
		c := out[i].Version.Compare(out[j].Version)
		if c != 0 {
			return c > 0
		}
		return out[i].Version.Precision() > out[j].Version.Precision()
	})
	return out
}

// WithoutFloating drops moving tags (v4) that a more precise tag of the same
// series (v4.2.1) makes redundant. Input must be newest first.
func WithoutFloating(rs []Release) []Release {
	var out []Release
	for _, r := range rs {
		if r.Version.IsFloating() && hasMorePrecise(rs, r.Version) {
			continue
		}
		out = append(out, r)
	}
	return out
}

func hasMorePrecise(rs []Release, v Version) bool {
	for _, r := range rs {
		if r.Version.Precision() <= v.Precision() || r.Version.Prerelease != v.Prerelease {
			continue
		}
		same := true
		for i := range v.Parts {
			if r.Version.Parts[i] != v.Parts[i] {
				same = false
			}
		}
		if same {
			return true
		}
	}
	return false
}

// Upgrade is a newer version for a pinned one.
type Upgrade struct {
	To    Release
	Major bool
	// Refresh is true when the version stays the same and only the commit
	// moves: a SHA pin whose tag has since been pointed at a newer commit.
	Refresh bool
}

// FindUpgrade picks the release that current should move to, in the style
// the user pinned: v3 moves to v4 (when a v4 tag exists), v3.1.0 to v4.2.1.
// When the repository has no tag at the pinned precision for the newest
// version, the newest full tag is used. ok is false when current is up to
// date or isn't a version.
func FindUpgrade(current string, tags []Tag) (u Upgrade, ok bool) {
	cur, isVersion := ParseVersion(current)
	if !isVersion {
		return Upgrade{}, false
	}
	releases := Releases(tags, cur.Prerelease)
	if len(releases) == 0 {
		return Upgrade{}, false
	}
	newest := releases[0]
	target := newest
	if want := newest.Version.Format(cur.Precision()); want != newest.Tag.Name {
		for _, r := range releases {
			if r.Tag.Name == want {
				target = r
				break
			}
		}
	}
	if target.Version.Compare(cur) <= 0 || target.Tag.Name == current {
		return Upgrade{}, false
	}
	return Upgrade{To: target, Major: target.Version.Major() > cur.Major()}, true
}

// FindUpgradeForUse is FindUpgrade for a use as found in a workflow. For a
// SHA pin with nothing newer to move to, it also notices that the tag named
// in the comment now points at a different commit, and offers that commit:
// the user pinned a version, so the pin follows that version.
func FindUpgradeForUse(u Use, tags []Tag) (Upgrade, bool) {
	if upgrade, ok := FindUpgrade(u.Version, tags); ok {
		return upgrade, true
	}
	if !u.IsSHA {
		return Upgrade{}, false
	}
	for _, r := range Releases(tags, true) {
		if r.Tag.Name == u.Version && r.Tag.Commit != "" && !strings.EqualFold(r.Tag.Commit, u.Ref) {
			return Upgrade{To: r, Refresh: true}, true
		}
	}
	return Upgrade{}, false
}

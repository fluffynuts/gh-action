package actions

import "testing"

func tags(names ...string) []Tag {
	var out []Tag
	for _, n := range names {
		out = append(out, Tag{Name: n, Commit: "sha-" + n})
	}
	return out
}

func TestFindUpgrade(t *testing.T) {
	cases := []struct {
		name    string
		current string
		tags    []Tag
		want    string
		major   bool
	}{
		{"floating major moves to floating major", "v3", tags("v3", "v3.1.0", "v4", "v4.2.1"), "v4", true},
		{"full version moves to full version", "v3.1.0", tags("v3", "v3.1.0", "v4", "v4.2.1", "v4.2.0"), "v4.2.1", true},
		{"minor-precision pin", "v4.1", tags("v4", "v4.1", "v4.2", "v4.2.3"), "v4.2", false},
		{"no leading v is kept", "3.1.0", tags("3.1.0", "3.2.0"), "3.2.0", false},
		{"floating tag missing falls back to full tag", "v3", tags("v3.0.0", "v4.0.1"), "v4.0.1", true},
		{"up to date floating", "v4", tags("v4", "v4.2.1"), "", false},
		{"up to date full", "v4.2.1", tags("v4", "v4.2.1"), "", false},
		{"never downgrades", "v5", tags("v4", "v4.2.1"), "", false},
		{"prereleases ignored for stable pin", "v4", tags("v4", "v5.0.0-beta.1"), "", false},
		{"prerelease pin may move to a newer prerelease", "v5.0.0-beta.1", tags("v5.0.0-beta.1", "v5.0.0-beta.2"), "v5.0.0-beta.2", false},
		{"non-version tags ignored", "v1", tags("main", "latest", "v1", "release/v2"), "", false},
		{"non-version pin", "main", tags("v1"), "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			u, ok := FindUpgrade(c.current, c.tags)
			if c.want == "" {
				if ok {
					t.Fatalf("expected no upgrade, got %s", u.To.Tag.Name)
				}
				return
			}
			if !ok || u.To.Tag.Name != c.want {
				t.Fatalf("want %s, got ok=%v %+v", c.want, ok, u.To.Tag.Name)
			}
			if u.Major != c.major {
				t.Fatalf("major: want %v, got %v", c.major, u.Major)
			}
		})
	}
}

func TestWithoutFloating(t *testing.T) {
	rs := WithoutFloating(Releases(tags("v4", "v4.2.1", "v4.2.0", "v3", "v3.1.0", "v2", "v1.0.0"), false))
	var got []string
	for _, r := range rs {
		got = append(got, r.Tag.Name)
	}
	want := []string{"v4.2.1", "v4.2.0", "v3.1.0", "v2", "v1.0.0"}
	if len(got) != len(want) {
		t.Fatalf("got %v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v want %v", got, want)
		}
	}
}

func commitTags(pairs ...string) []Tag {
	var out []Tag
	for i := 0; i < len(pairs); i += 2 {
		out = append(out, Tag{Name: pairs[i], Commit: pairs[i+1]})
	}
	return out
}

func shaPin(version, sha string) Use {
	return Use{Action: "actions/checkout", Repo: "actions/checkout", Ref: sha, IsSHA: true, Version: version}
}

func TestFindUpgradeForUseRefreshesAStaleSHAPinOfTheSameVersion(t *testing.T) {
	cases := []struct {
		name string
		use  Use
		tags []Tag
	}{
		{"floating tag that moved", shaPin("v4", "oldsha"), commitTags("v4", "newsha", "v4.2.1", "newsha", "v4.2.0", "oldsha")},
		{"full version whose tag points elsewhere", shaPin("v4.2.1", "oldsha"), commitTags("v4.2.1", "newsha", "v4", "newsha")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			u, ok := FindUpgradeForUse(c.use, c.tags)
			if !ok || !u.Refresh || u.To.Tag.Name != c.use.Version || u.To.Tag.Commit != "newsha" || u.Major {
				t.Fatalf("got ok=%v %+v", ok, u)
			}
		})
	}
}

func TestFindUpgradeForUseLeavesAnUpToDateSHAPinAlone(t *testing.T) {
	if u, ok := FindUpgradeForUse(shaPin("v4", "NewSha"), commitTags("v4", "newsha", "v4.2.1", "newsha")); ok {
		t.Fatalf("pinned to the tag's current commit (compared case-insensitively), got %+v", u)
	}
}

func TestFindUpgradeForUsePrefersANewerVersionToARefresh(t *testing.T) {
	u, ok := FindUpgradeForUse(shaPin("v4", "oldsha"), commitTags("v5", "c5", "v5.0.0", "c5", "v4", "newsha", "v4.2.1", "newsha"))
	if !ok || u.Refresh || u.To.Tag.Name != "v5" || !u.Major {
		t.Fatalf("got ok=%v %+v", ok, u)
	}
	u, ok = FindUpgradeForUse(shaPin("v4.1.0", "oldsha"), commitTags("v4.2.0", "c2", "v4.1.0", "newsha"))
	if !ok || u.Refresh || u.To.Tag.Name != "v4.2.0" {
		t.Fatalf("got ok=%v %+v", ok, u)
	}
}

func TestFindUpgradeForUseIgnoresACommentNamingNoTag(t *testing.T) {
	if u, ok := FindUpgradeForUse(shaPin("v9", "oldsha"), commitTags("v4", "newsha")); ok {
		t.Fatalf("got %+v", u)
	}
}

func TestFindUpgradeForUseNeverRefreshesAnUnpinnedRef(t *testing.T) {
	use := Use{Ref: "v4", Version: "v4"}
	if u, ok := FindUpgradeForUse(use, commitTags("v4", "anything", "v4.2.1", "anything")); ok {
		t.Fatalf("got %+v", u)
	}
	u, ok := FindUpgradeForUse(Use{Ref: "v3", Version: "v3"}, commitTags("v3", "a", "v4", "b"))
	if !ok || u.Refresh || u.To.Tag.Name != "v4" {
		t.Fatalf("got ok=%v %+v", ok, u)
	}
}

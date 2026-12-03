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

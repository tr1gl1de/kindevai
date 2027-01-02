package domain

import "testing"

func TestPathWithAddsOnlyCleanAbsoluteDirectoriesAfterThePath(t *testing.T) {
	t.Parallel()
	many := make([]string, 0, MaxPathDirs+5)
	wantMany := "/bin"
	for i := range MaxPathDirs + 5 {
		d := "/opt/d" + string(rune('a'+i%26)) + string(rune('a'+i/26))
		many = append(many, d)
		if i < MaxPathDirs {
			wantMany += ":" + d
		}
	}
	for name, tc := range map[string]struct {
		path string
		dirs []string
		want string
	}{
		"after the path, in order":      {"/usr/bin:/bin", []string{"/data/sdks/go/1.27.5/bin", "/usr/local/go/bin"}, "/usr/bin:/bin:/data/sdks/go/1.27.5/bin:/usr/local/go/bin"},
		"each once":                     {"/usr/bin", []string{"/a", "/a", "/usr/bin"}, "/usr/bin:/a"},
		"relative and unclean left out": {"/usr/bin", []string{"bin", ".", "", "/a/../b", "/a/"}, "/usr/bin"},
		"no separator smuggled in":      {"/usr/bin", []string{"/a:/tmp/evil"}, "/usr/bin"},
		"nothing to add":                {"/usr/bin", nil, "/usr/bin"},
		"an empty path":                 {"", []string{"/a"}, "/a"},
		"bounded":                       {"/bin", many, wantMany},
	} {
		if got := PathWith(tc.path, tc.dirs); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}

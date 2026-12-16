package domain

import (
	"strings"
	"testing"
)

// AC (KIN-426): the attempt's Codex config is the operator's without any `projects` table, so no path is trusted; the
// rest stays byte for byte (comments too, except those inside a dropped table); a file the parser cannot read is refused, never passed on.
func TestCodexConfigWithoutProjects(t *testing.T) {
	t.Parallel()
	in := "# operator\nmodel = \"gpt-5\"\n" +
		"projects.\"/work\".trust_level = \"trusted\"\n" +
		"[projects.\"/home/u/work\"]\ntrust_level = \"trusted\"\n" +
		"# dropped with the table above\n[mcp_servers.docs]\ncommand = \"x\"\nargs = [\n  \"a\", # c\n  \"b\",\n]\n" +
		"[[projects]]\npath = \"/x\"\n" +
		"[projects]\n\"/y\" = { trust_level = \"trusted\" }\n" +
		"[profiles.fast]\nmodel = \"o\"\nprojects = \"not the root table\"\n" +
		"[ projects . 'z' ]\ntrust_level = \"trusted\"\n"
	got, err := CodexConfigWithoutProjects([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	want := "# operator\nmodel = \"gpt-5\"\n" +
		"[mcp_servers.docs]\ncommand = \"x\"\nargs = [\n  \"a\", # c\n  \"b\",\n]\n" +
		"[profiles.fast]\nmodel = \"o\"\nprojects = \"not the root table\"\n"
	if string(got) != want {
		t.Errorf("got:\n%q\nwant:\n%q", got, want)
	}
	for _, bad := range []string{"projects = {\n", "[projects\n", "a = 1\na = 2\n"} {
		if _, err := CodexConfigWithoutProjects([]byte(bad)); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if got, err := CodexConfigWithoutProjects(nil); err != nil || len(got) != 0 {
		t.Errorf("empty: %q %v", got, err)
	}
	if strings.Contains(want, "trust_level") {
		t.Fatal("bad fixture")
	}
}

package domain

import "testing"

func TestWithSection(t *testing.T) {
	t.Parallel()
	const a, b = "<!-- kindevai:task -->\none\n<!-- /kindevai:task -->", "<!-- kindevai:task -->\ntwo\n<!-- /kindevai:task -->"
	for name, tc := range map[string]struct{ body, want string }{
		"empty":                        {"", b + "\n"},
		"after the text":               {"Hello\r\n", "Hello\n\n" + b + "\n"},
		"replaced, people's text kept": {"Before\n\n" + a + "\n\nAfter", "Before\n\n" + b + "\n\nAfter"},
		"end mark lost":                {"Before\n<!-- kindevai:task -->\none", "Before\n<!-- kindevai:task -->\none\n\n" + b + "\n"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := WithSection(tc.body, " two\n")
			if got != tc.want {
				t.Fatalf("got %q\nwant %q", got, tc.want)
			}
			if tc.body != "Before\n<!-- kindevai:task -->\none" && WithSection(got, "two") != got {
				t.Fatal("writing the same section again changes the body")
			}
		})
	}
}

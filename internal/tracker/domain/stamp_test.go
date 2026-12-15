package domain

import "testing"

// KIN-385: the card's run version changes with its fields, its comments and its files, and only with them.
func TestCardStampToken(t *testing.T) {
	t.Parallel()
	base := CardStamp{Version: 3, Comments: "c1::", Files: "a1:"}
	if base.Token() != (CardStamp{Version: 3, Comments: "c1::", Files: "a1:"}).Token() {
		t.Fatal("the same card gives another token")
	}
	if len(base.Token()) != 16 {
		t.Fatalf("token %q", base.Token())
	}
	for name, s := range map[string]CardStamp{
		"field edited":    {Version: 4, Comments: "c1::", Files: "a1:"},
		"comment added":   {Version: 3, Comments: "c1::,c2::", Files: "a1:"},
		"comment edited":  {Version: 3, Comments: "c1:t1:", Files: "a1:"},
		"file purged":     {Version: 3, Comments: "c1::", Files: "a1:t2"},
		"file moved over": {Version: 3, Comments: "c1::a1:", Files: ""},
		"linked":          {Version: 3, Comments: "c1::", Files: "a1:", Links: "blocks:i2:1"},
	} {
		if s.Token() == base.Token() {
			t.Errorf("%s: the token stayed", name)
		}
	}
}

package httpapi

import (
	"encoding/json"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

// KIN-687 AC3: the page of a YouTrack issue gives each link its kind and keeps YouTrack's own wording.
func TestDetailLinksHaveAKindAndTheirWording(t *testing.T) {
	t.Parallel()
	v := detailView(app.BoardStatus{ShortName: "SHOP"}, &domain.IssueDetail{Links: []domain.DetailLink{
		{Relation: "подзадача", Kind: domain.LinkSubtask, IssueID: "SHOP-2", Summary: "Epic"}}})
	raw, err := json.Marshal(v.Links)
	if err != nil {
		t.Fatal(err)
	}
	var got []map[string]any
	if err := json.Unmarshal(raw, &got); err != nil || len(got) != 1 {
		t.Fatalf("%s: %v", raw, err)
	}
	if l := got[0]; l["kind"] != "subtask" || l["relation"] != "подзадача" || l["issueId"] != "SHOP-2" || l["here"] != true {
		t.Fatalf("link = %s", raw)
	}
}

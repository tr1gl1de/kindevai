package sqlite_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
)

// KIN-688: the links of a board's cards are read through the copy's key. Searched by the project alone, every card asked for
// would read every issue of the project, and the panel's one connection would wait for it.
func TestLinkStatesSearchTheLinkedIssueByItsKey(t *testing.T) {
	t.Parallel()
	d, queries := dbtest.OpenCounted(t)
	r := sqlite.New(d)
	var err error
	statements := queries.Record(func() {
		_, err = r.LinkStates(t.Context(), []domain.IssueKey{{ProjectID: "p1", IssueID: "SHOP-1"}}, false)
	})
	if err != nil || len(statements) != 1 {
		t.Fatalf("%d statements, %v", len(statements), err)
	}
	rows, err := d.QueryContext(t.Context(), "EXPLAIN QUERY PLAN "+statements[0].SQL, statements[0].Args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"s", "o"} {
		if !slices.ContainsFunc(plan, func(line string) bool {
			return strings.HasPrefix(line, "SEARCH "+table+" ") && strings.Contains(line, "(project_id=? AND issue_id=?)")
		}) {
			t.Errorf("%s is not searched by its key:\n%s", table, strings.Join(plan, "\n"))
		}
	}
}

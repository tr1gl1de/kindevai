package sqlite_test

import (
	"context"
	"database/sql"
	"strings"
	"sync"
	"testing"
	"time"

	auditdb "github.com/tr1gl1de/kindevai/internal/audit/adapters/sqlite"
	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/ghrunners/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/ghrunners/app"
	"github.com/tr1gl1de/kindevai/internal/ghrunners/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	runnersdb "github.com/tr1gl1de/kindevai/internal/runners/adapters/sqlite"
	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
)

const secretToken = "AAREGISTRATIONTOKENNEVERSTORED42"

type tokenGitHub struct{}

func (tokenGitHub) App(context.Context) (int64, error) { return 1, nil }

func (tokenGitHub) Repositories(context.Context) ([]domain.Repository, domain.Suspensions, error) {
	return nil, nil, nil
}
func (tokenGitHub) Runners(context.Context, domain.Repository) ([]app.GitHubRunner, error) {
	return nil, nil
}
func (tokenGitHub) Token(context.Context, domain.Repository, string) (string, time.Time, error) {
	return secretToken, t0.Add(time.Hour), nil
}
func (tokenGitHub) SetLabels(context.Context, domain.Repository, int64, []string) error { return nil }
func (tokenGitHub) RemoveLabels(context.Context, domain.Repository, int64) error        { return nil }
func (tokenGitHub) DeleteRunner(context.Context, domain.Repository, int64) error        { return nil }

type workloadsNode struct{}

func (workloadsNode) Node(_ context.Context, id string) (app.NodeInfo, error) {
	return app.NodeInfo{ID: id, Approved: true, Workloads: true, Modes: []string{protocol.DockerModeDind}}, nil
}

// AC (KIN-214): the registration token is never written to the database — not to the outbox, the runner's
// command log, the audit log or the context's tables — and reaches only the agent's live session.
func TestRegistrationTokenIsNeverStored(t *testing.T) {
	t.Parallel()
	d := dbtest.Open(t)
	node(t, d, "a1")
	tx := db.Transactor{DB: d}
	out := messaging.NewOutbox(d, messaging.Config{PollInterval: time.Hour})
	audit := &auditapp.Service{Repo: auditdb.New(d), Now: time.Now}
	ch := &runnersapp.Channel{Repo: runnersdb.New(d), Tx: tx, Now: time.Now, NewID: func() string { return "epoch" }}
	repo := sqlite.New(d)
	svc := &app.Service{Repo: repo, Nodes: workloadsNode{}, Commands: ch, Outbox: out, Tx: tx, Audit: audit,
		GitHub: tokenGitHub{}, Now: time.Now, NewID: func() string { return "x" }}
	if err := repo.SaveRepository(t.Context(), domain.Repository{ID: 1, InstallationID: 2, FullName: "acme/app", Private: true, SyncedAt: t0}); err != nil {
		t.Fatal(err)
	}
	rs, err := svc.Deploy(t.Context(), auth.Principal{UserID: "u1", Owner: true},
		app.DeployInput{NodeIDs: []string{"a1"}, Count: 1, RepositoryID: 1})
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var live []protocol.WorkloadsToken
	got := make(chan struct{}, 1)
	svc.Attach("a1", "s1", func(_ context.Context, typ string, payload any) error {
		mu.Lock()
		defer mu.Unlock()
		live = append(live, payload.(protocol.WorkloadsToken))
		got <- struct{}{}
		return nil
	})
	out.Handle(app.TopicToken, svc.HandleToken)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- out.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })

	if err := svc.TokenRequest(t.Context(), "a1", protocol.WorkloadsTokenRequest{RequestID: "q1", RunnerID: rs[0].ID,
		Kind: protocol.TokenRegistration}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-got:
	case <-time.After(10 * time.Second):
		t.Fatal("no token answer")
	}
	mu.Lock()
	if live[0].Token != secretToken || live[0].RequestID != "q1" {
		t.Fatalf("answer %v", live[0])
	}
	mu.Unlock()
	if hits := scanAll(t, d, rs[0].Name); len(hits) < 3 { // the scan sees the runner, the apply in its command log and the audit
		t.Fatalf("the scan found the runner's name only in %v", hits)
	}
	if hits := scanAll(t, d, secretToken); len(hits) > 0 {
		t.Fatalf("the token is stored in %v", hits)
	}
}

// scanAll returns the tables holding needle in any text or blob column.
func scanAll(t *testing.T, d *sql.DB, needle string) []string {
	t.Helper()
	var hits []string
	for _, tbl := range tables(t, d) {
		if tableHolds(t, d, tbl, needle) {
			hits = append(hits, tbl)
		}
	}
	return hits
}

func tables(t *testing.T, d *sql.DB) []string {
	t.Helper()
	rows, err := d.QueryContext(t.Context(), "SELECT name FROM sqlite_master WHERE type = 'table'")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		out = append(out, n)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func tableHolds(t *testing.T, d *sql.DB, table, needle string) bool {
	t.Helper()
	rows, err := d.QueryContext(t.Context(), `SELECT * FROM "`+table+`"`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		for _, v := range vals {
			switch x := v.(type) {
			case string:
				found = found || strings.Contains(x, needle)
			case []byte:
				found = found || strings.Contains(string(x), needle)
			}
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return found
}

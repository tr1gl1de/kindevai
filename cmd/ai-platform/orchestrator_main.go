package main

import (
	"context"
	"fmt"

	orchdomain "github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	projectsdomain "github.com/tr1gl1de/kindevai/internal/projects/domain"
)

// The main chat (KIN-652) covers the projects whose AI the person may manage, asked anew on every call.

// Projects implements orchapp.ProjectLister.
func (a orchestratorAccess) Projects(ctx context.Context, userID string) ([]orchdomain.ProjectRef, error) {
	users, err := a.projects.Users.ByIDs(ctx, []string{userID})
	if err != nil {
		return nil, fmt.Errorf("loading account: %w", err)
	}
	u, ok := users[userID]
	if !ok || u.Disabled {
		return nil, nil
	}
	seen, err := a.projects.List(ctx, projectsdomain.Actor{UserID: u.ID, Login: u.Login, Owner: u.Owner})
	if err != nil {
		return nil, err
	}
	var out []orchdomain.ProjectRef
	for _, p := range seen {
		// The list carries the person's role, which is all CanManageAI looks at: no query per project on every poll.
		if u.Owner || p.MyRole == string(projectsdomain.RoleProjectAdmin) {
			out = append(out, orchdomain.ProjectRef{ID: p.Project.ID, Name: string(p.Project.Name), Slug: string(p.Project.Slug)})
		}
	}
	return out, nil
}

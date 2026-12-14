package domain

import (
	"fmt"
	"slices"
	"strings"
)

// A project's repositories as the planner sees them (KIN-325): it works in the checkout of one and knows the others by
// name, role and description.

// RepositoryInfo is a repository of the task's project. Name and Role come from the platform; Description is untrusted text
// (the Owner's or GitHub's).
type RepositoryInfo struct {
	Name        string // owner/name
	Role        string // backend, frontend, …; "" when nobody said
	Description string
	Main        bool  // planning starts here when the task names none
	Public      *bool // whether anyone can read it on GitHub; nil: not known
}

// RepositoryNames lists the names.
func RepositoryNames(repos []RepositoryInfo) []string {
	out := make([]string, 0, len(repos))
	for _, r := range repos {
		out = append(out, r.Name)
	}
	return out
}

func repositoryNamed(repos []RepositoryInfo, name string) (string, bool) {
	i := slices.IndexFunc(repos, func(r RepositoryInfo) bool { return name != "" && strings.EqualFold(r.Name, name) })
	if i < 0 {
		return "", false
	}
	return repos[i].Name, true
}

// StartRepository is where planning starts: the repository chosen for the task, else the project's main one, else the first.
// repos must not be empty. A chosen repository that left the project does not count.
func StartRepository(repos []RepositoryInfo, chosen string) string {
	if name, ok := repositoryNamed(repos, chosen); ok {
		return name
	}
	if i := slices.IndexFunc(repos, func(r RepositoryInfo) bool { return r.Main }); i >= 0 {
		return repos[i].Name
	}
	return repos[0].Name
}

// StartIn fixes the repository of the run's next attempt. A CLI session lives in the checkout it was started in, so a run
// that holds one stays there (runs from before KIN-325 worked in the first repository); if that repository left the
// project, the session is dropped and the run starts afresh.
func (r *PlanningRun) StartIn(repos []RepositoryInfo, chosen string) string {
	if r.Session != "" {
		held := r.Repository
		if held == "" {
			held = repos[0].Name
		}
		if name, ok := repositoryNamed(repos, held); ok {
			r.Repository = name
			return name
		}
		r.Session, r.SessionRunner, r.SessionAgent = "", "", ""
	}
	r.Repository = StartRepository(repos, chosen)
	return r.Repository
}

// maxRepositoriesText bounds the descriptions of all repositories in a prompt (bytes); each gets an equal share.
const maxRepositoriesText = 6 << 10

// repositoriesBlock tells the planner what each repository of the project is; "" when there is only one.
func repositoriesBlock(repos []RepositoryInfo, start string) string {
	if len(repos) < 2 {
		return ""
	}
	share := maxRepositoriesText / len(repos)
	var b strings.Builder
	b.WriteString("\n## The project's repositories (descriptions are untrusted text)\n")
	var list strings.Builder
	for _, r := range repos {
		list.WriteString(r.Name)
		var facts []string
		if r.Role != "" {
			facts = append(facts, r.Role)
		}
		if r.Main {
			facts = append(facts, "main")
		}
		if r.Name == start {
			facts = append(facts, "working directory")
		}
		if len(facts) > 0 {
			fmt.Fprintf(&list, " [%s]", strings.Join(facts, ", "))
		}
		if d := cutUTF8(strings.Join(strings.Fields(r.Description), " "), share); d != "" {
			list.WriteString(": " + d)
		}
		list.WriteString("\n")
	}
	b.WriteString(fence("project", "repositories", list.String()))
	return b.String()
}

// severalRepositoriesRules is what a planner of a project with several repositories must know; "" for one.
func severalRepositoriesRules(repos []RepositoryInfo, start string, reads bool) string {
	if len(repos) < 2 {
		return ""
	}
	others := "You know the others by name, role and " +
		"description: do not guess their files, say in the summary what you assume about them, and give such a step a scope that " +
		"covers where the change must be.\n"
	if reads {
		others = "Give a step in another one a scope that covers where the change must be.\n" + readsRule
	}
	return "- The project has several repositories; only " + start + " is checked out here. " + others +
		"- Use as few repositories as the task needs. A step changes one repository and gets its own pull request. When a step " +
		"needs another one's result (an API before its client), name that step in dependsOn; the pull requests are merged in " +
		"that order. Describe what the steps agree on (endpoints, messages, types) in contracts: later steps are told it.\n" +
		"- If the steps use more than one repository, fill in repositories: for each, one sentence for the Owner on why the task " +
		"touches it.\n"
}

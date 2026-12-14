package github_test

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Objects of the size GitHub really sends (KIN-347): a list of tiny objects hid that a page of real ones was longer
// than what the client read.

const text160 = "Payments service: принимает платежи, сверяет выписки и отправляет чеки; see docs/architecture.md for the map. "

func realUser(login string) map[string]any {
	u := map[string]any{"login": login, "id": 1234567, "node_id": "MDEyOk9yZ2FuaXphdGlvbjEyMzQ1Njc=", "type": "Organization",
		"avatar_url": "https://avatars.githubusercontent.com/u/1234567?v=4", "gravatar_id": "", "site_admin": false, "user_view_type": "public"}
	for _, k := range []string{"followers", "following{/other_user}", "gists{/gist_id}", "starred{/owner}{/repo}", "subscriptions", "orgs", "repos",
		"events{/privacy}", "received_events"} {
		name, _, _ := strings.Cut(k, "{")
		u[name+"_url"] = "https://api.github.com/users/" + login + "/" + k
	}
	u["url"], u["html_url"] = "https://api.github.com/users/"+login, "https://github.com/"+login
	return u
}

// realRepo is a repository of an organisation as GET /installation/repositories lists it: about 7 KiB.
func realRepo(id int, owner, name string, archived bool) map[string]any {
	full := owner + "/" + name
	r := map[string]any{"id": id, "node_id": fmt.Sprintf("R_kgDO%08d", id), "name": name, "full_name": full, "private": true,
		"owner": realUser(owner), "organization": realUser(owner), "html_url": "https://github.com/" + full,
		"description": strings.Repeat(text160, 3), "fork": false, "archived": archived, "disabled": false, "default_branch": "dev",
		"url": "https://api.github.com/repos/" + full, "homepage": "https://example.com/" + name, "language": "TypeScript", "size": 18234,
		"created_at": "2024-01-26T19:01:12Z", "updated_at": "2026-11-24T19:14:43Z", "pushed_at": "2026-11-24T19:06:43Z",
		"git_url": "git://github.com/" + full + ".git", "ssh_url": "git@github.com:" + full + ".git",
		"clone_url": "https://github.com/" + full + ".git", "svn_url": "https://github.com/" + full, "mirror_url": nil,
		"stargazers_count": 80, "watchers_count": 80, "forks_count": 9, "open_issues_count": 12, "visibility": "private",
		"topics":      []string{"payments", "typescript", "microservice", "event-driven", "postgresql", "kubernetes", "internal", "billing"},
		"permissions": map[string]bool{"admin": false, "maintain": false, "push": false, "triage": false, "pull": false},
		"license": map[string]any{"key": "apache-2.0", "name": "Apache License 2.0", "spdx_id": "Apache-2.0",
			"url": "https://api.github.com/licenses/apache-2.0", "node_id": "MDc6TGljZW5zZTI="},
		"custom_properties": map[string]string{"team": "platform", "tier": "critical", "cost-center": "R&D 42"}}
	for _, k := range []string{"archive{/archive_format}{/ref}", "assignees{/user}", "blobs{/sha}", "branches{/branch}", "collaborators{/collaborator}",
		"comments{/number}", "commits{/sha}", "compare/{base}...{head}", "contents/{+path}", "contributors", "deployments", "downloads", "events", "forks",
		"git_commits{/sha}", "git_refs{/sha}", "git_tags{/sha}", "hooks", "issue_comment{/number}", "issue_events{/number}", "issues{/number}",
		"keys{/key_id}", "labels{/name}", "languages", "merges", "milestones{/number}", "notifications{?since,all,participating}", "pulls{/number}",
		"releases{/id}", "stargazers", "statuses/{sha}", "subscribers", "subscription", "tags", "teams", "trees{/sha}"} {
		field, _, _ := strings.Cut(strings.ReplaceAll(k, "/{", "{"), "{")
		r[field+"_url"] = "https://api.github.com/repos/" + full + "/" + k
	}
	for _, k := range []string{"has_issues", "has_projects", "has_downloads", "has_wiki", "has_pages", "has_discussions", "allow_forking", "is_template",
		"web_commit_signoff_required"} {
		r[k] = true
	}
	return r
}

// realPull is a pull request with a body of n characters; its head and base carry the whole repository.
func realPull(number int, owner, name, head, base, sha string, n int) map[string]any {
	repo := realRepo(1, owner, name, false)
	return map[string]any{"number": number, "state": "open", "merged": false, "mergeable_state": "clean", "title": "A pull request",
		"html_url": fmt.Sprintf("https://github.com/%s/%s/pull/%d", owner, name, number), "user": realUser("dev-bot"),
		"body": strings.Repeat("ж", n), "merge_commit_sha": sha,
		"head": map[string]any{"label": owner + ":" + head, "ref": head, "sha": sha, "user": realUser(owner), "repo": repo},
		"base": map[string]any{"label": owner + ":" + base, "ref": base, "sha": sha, "user": realUser(owner), "repo": repo}}
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// Command fakeyoutrack is a read-only YouTrack with generated issues, for scripts/measure-tracker.sh (KIN-253): the
// projects and sizes are its arguments, e.g. `fakeyoutrack -addr 127.0.0.1:18099 BOARD=2000 BIG=10000`. Every fifth issue
// is blocked by the one before it; each has a description and two comments. It accepts any token and refuses writes. As in
// the real one, a search that names an unknown project or tag is HTTP 400 (KIN-348); the tags that exist are lines of the
// file -tags, read on every request, next to the generated area-0…area-6.
//
// With -writes <file> it also takes comments (POST /api/issues/<id>/comments) and work items (POST
// .../timeTracking/workItems) and appends each request as one line "<path> <body>" to that file, for the tests of
// scripts/yt-comment.py and scripts/task-time.sh (KIN-490); -types lists the work item types of its projects.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// term is a project or tag named in a search.
var term = regexp.MustCompile(`(project|tag): \{([^}]*)\}`)

var states = []string{"Backlog", "To do", "Develop", "Review"}

// issue is issue n of the project with the internal number pid: ids look like YouTrack's, "<pid>-<n>".
func issue(project string, pid, n int) map[string]any {
	id := func(n int) string { return fmt.Sprintf("%d-%d", pid, n) }
	open := map[string]any{"$type": "UnlimitedVisibility"}
	comment := func(k int) any {
		return map[string]any{"id": fmt.Sprintf("4-%d%d", n, k), "text": strings.Repeat("A comment. ", 30), "created": 1767261600000 + k,
			"deleted": false, "author": map[string]any{"fullName": "Jane Doe"}, "visibility": open}
	}
	links := []any{}
	if n%5 == 0 {
		links = append(links, map[string]any{"direction": "INWARD", "issues": []any{map[string]any{"id": id(n - 1)}},
			"linkType": map[string]any{"name": "Depend", "sourceToTarget": "is required for", "targetToSource": "depends on"}})
	}
	return map[string]any{"id": id(n), "idReadable": fmt.Sprintf("%s-%d", project, n), "summary": fmt.Sprintf("Issue %d of %s", n, project),
		"description": strings.Repeat("Some text. ", 100), "project": map[string]any{"shortName": project}, "resolved": nil,
		"attachments": []any{}, "links": links, "tags": []any{map[string]any{"name": "area-" + strconv.Itoa(n%7)}}, "visibility": open,
		"comments": []any{comment(1), comment(2)}, "customFields": []any{map[string]any{"$type": "StateIssueCustomField", "name": "Stage",
			"value": map[string]any{"name": states[n%len(states)]}}}}
}

func main() {
	addr := flag.String("addr", "127.0.0.1:18099", "listen address")
	tagFile := flag.String("tags", "", "file with the tags that exist, one per line")
	writes := flag.String("writes", "", "file that records accepted POSTs (comments, work items); without it writes are refused")
	types := flag.String("types", "", "comma-separated work item types that exist in every project")
	failFile := flag.String("failposts", "", "while this file exists, work item POSTs fail with HTTP 500 (flush retry tests)")
	flag.Parse()
	type project struct {
		name string
		size int
	}
	projects := []project{}
	for _, a := range flag.Args() {
		name, size, _ := strings.Cut(a, "=")
		n, err := strconv.Atoi(size)
		if err != nil {
			log.Fatalf("%q: want PROJECT=ISSUES", a)
		}
		projects = append(projects, project{name, n})
	}
	unknown := func(query string) bool {
		file, _ := os.ReadFile(*tagFile) // none: only the generated tags exist
		tags := strings.Split(string(file), "\n")
		for _, m := range term.FindAllStringSubmatch(query, -1) {
			known := m[1] == "tag" && (slices.Contains(tags, m[2]) || strings.HasPrefix(m[2], "area-"))
			for _, p := range projects {
				known = known || m[1] == "project" && p.name == m[2]
			}
			if !known {
				return true
			}
		}
		return false
	}
	handle := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		enc := json.NewEncoder(w)
		if r.Method == http.MethodPost && *writes != "" {
			readable, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/api/issues/"), "/")
			key, num, _ := strings.Cut(readable, "-")
			n, _ := strconv.Atoi(num)
			ok := slices.ContainsFunc(projects, func(p project) bool { return p.name == key && n >= 1 && n <= p.size })
			if !strings.HasPrefix(r.URL.Path, "/api/issues/") || !ok || (rest != "comments" && rest != "timeTracking/workItems") {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			if _, err := os.Stat(*failFile); *failFile != "" && err == nil && rest == "timeTracking/workItems" {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			body, _ := io.ReadAll(r.Body)
			f, err := os.OpenFile(*writes, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
			if err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			_, _ = fmt.Fprintf(f, "%s %s\n", r.URL.Path, strings.ReplaceAll(string(body), "\n", " "))
			_ = f.Close()
			_ = enc.Encode(map[string]any{"id": "9-1"})
			return
		}
		if issueID, ok := strings.CutSuffix(strings.TrimPrefix(r.URL.Path, "/api/issues/"), "/timeTracking/workItems"); ok && r.Method == http.MethodGet && *writes != "" {
			items := []any{} // the work items POSTed so far, for duplicate checks
			data, _ := os.ReadFile(*writes)
			for _, line := range strings.Split(string(data), "\n") {
				path, body, _ := strings.Cut(line, " ")
				var item map[string]any
				if path == "/api/issues/"+issueID+"/timeTracking/workItems" && json.Unmarshal([]byte(body), &item) == nil {
					items = append(items, item)
				}
			}
			_ = enc.Encode(items)
			return
		}
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		q := r.URL.Query()
		switch r.URL.Path {
		case "/api/users/me":
			_ = enc.Encode(map[string]any{"login": "robot"})
			return
		case "/api/admin/projects":
			out := []any{}
			for pid, p := range projects {
				out = append(out, map[string]any{"id": "0-" + strconv.Itoa(pid), "shortName": p.name, "name": p.name, "archived": false})
			}
			_ = enc.Encode(out)
			return
		}
		if name, ok := strings.CutPrefix(r.URL.Path, "/api/admin/projects/"); ok && strings.HasSuffix(name, "/timeTrackingSettings") {
			out := []any{}
			for i, t := range strings.Split(*types, ",") {
				if t != "" {
					out = append(out, map[string]any{"id": "tt-" + strconv.Itoa(i), "name": t})
				}
			}
			_ = enc.Encode(map[string]any{"workItemTypes": out})
			return
		}
		if r.URL.Path == "/api/issues" && unknown(q.Get("query")) {
			w.WriteHeader(http.StatusBadRequest)
			_ = enc.Encode(map[string]any{"error": "Bad Request", "error_description": "Can't parse search query"})
			return
		}
		if r.URL.Path == "/api/issues" {
			skip, _ := strconv.Atoi(q.Get("$skip"))
			top, _ := strconv.Atoi(q.Get("$top"))
			out := []any{}
			for pid, p := range projects {
				if strings.Contains(q.Get("query"), "project: {"+p.name+"}") && !strings.Contains(q.Get("query"), "tag: {") {
					for n := skip + 1; n <= min(p.size, skip+top); n++ {
						out = append(out, issue(p.name, pid, n))
					}
				}
			}
			_ = enc.Encode(out)
			return
		}
		id, comments := strings.CutSuffix(strings.TrimPrefix(r.URL.Path, "/api/issues/"), "/comments")
		first, num, _ := strings.Cut(id, "-")
		pid, err1 := strconv.Atoi(first)
		n, err2 := strconv.Atoi(num)
		if err1 != nil || err2 != nil || pid < 0 || pid >= len(projects) || n < 1 || n > projects[pid].size {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		i := issue(projects[pid].name, pid, n)
		if comments {
			_ = enc.Encode(i["comments"])
			return
		}
		_ = enc.Encode(i)
	}
	srv := &http.Server{Addr: *addr, Handler: http.HandlerFunc(handle), ReadHeaderTimeout: 5 * time.Second}
	fmt.Fprintln(os.Stderr, srv.ListenAndServe())
	os.Exit(1)
}

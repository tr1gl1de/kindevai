// Command fakeyoutrack is a read-only YouTrack with generated issues, for scripts/measure-tracker.sh (KIN-253): the
// projects and sizes are its arguments, e.g. `fakeyoutrack -addr 127.0.0.1:18099 BOARD=2000 BIG=10000`. Every fifth issue
// is blocked by the one before it; each has a description and two comments. It accepts any token and refuses writes.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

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
	handle := func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		enc := json.NewEncoder(w)
		q := r.URL.Query()
		if r.URL.Path == "/api/issues" {
			skip, _ := strconv.Atoi(q.Get("$skip"))
			top, _ := strconv.Atoi(q.Get("$top"))
			out := []any{}
			for pid, p := range projects {
				if strings.Contains(q.Get("query"), "{"+p.name+"}") {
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

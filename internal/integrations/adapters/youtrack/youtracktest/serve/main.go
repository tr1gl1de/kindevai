// Command serve runs the strict YouTrack of youtracktest for the browser flows (KIN-382), so that they and the Go tests
// meet the same one. It is not part of any build: the flow compiles it. Its project is read as JSON from stdin, its address
// goes to stdout, and it ends when stdin closes. GET /test/issues/<id> shows an issue as it is now.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/youtrack/youtracktest"
)

type world struct {
	Project string
	States  []youtracktest.State
	Issues  []youtracktest.Issue
	Refuse  map[string]string // state -> why a workflow refuses it
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	in := json.NewDecoder(os.Stdin)
	var w world
	if err := in.Decode(&w); err != nil {
		return err
	}
	s := youtracktest.Make(w.Project, w.States...)
	s.Refuse = func(_ *youtracktest.Issue, state string) string { return w.Refuse[state] }
	for i := range w.Issues {
		w.Issues[i].Created, w.Issues[i].Updated = time.Now().UnixMilli(), time.Now().UnixMilli()
	}
	s.Add(w.Issues...)
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.Handle("/", s)
	mux.HandleFunc("GET /test/issues/{id}", func(rw http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(rw).Encode(s.Issue(strings.TrimSpace(r.PathValue("id"))))
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	fmt.Printf("http://%s %s\n", ln.Addr(), s.Token)
	_, _ = io.Copy(io.Discard, io.MultiReader(in.Buffered(), os.Stdin))
	return srv.Close()
}

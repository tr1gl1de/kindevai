package main

import (
	"testing"

	runnershttp "github.com/tr1gl1de/kindevai/internal/runners/adapters/httpapi"
	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
	"github.com/tr1gl1de/kindevai/internal/server"
)

// KIN-266: a release build pins its version and uses the first --public-url origin; a missing module is an error.
func TestWireRunnerInstall(t *testing.T) {
	t.Parallel()
	h := &runnershttp.Handler{}
	if err := wireRunnerInstall([]server.Module{h}, "https://k.example.com, https://other.example.com", "1.4.0"); err != nil {
		t.Fatal(err)
	}
	if want := (runnersapp.InstallInfo{Server: "https://k.example.com", Version: "v1.4.0", CIWorkloads: true}); h.Install != want {
		t.Fatalf("install = %+v, want %+v", h.Install, want)
	}
	if err := wireRunnerInstall(nil, "", "1.4.0"); err == nil {
		t.Fatal("no runners module: want an error")
	}
}

package httpapi

import (
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/ghrunners/domain"
)

// KIN-624: a stored 0 makes the agent wait an hour, so the API says an hour.
func TestViewShowsTheWaitTheAgentKeeps(t *testing.T) {
	t.Parallel()
	for stored, want := range map[int64]int64{0: 3600, 900: 900} {
		got := view(domain.Runner{Spec: domain.Spec{DrainTimeoutSec: stored}}, time.Now()).DrainTimeoutSec
		if got != want {
			t.Errorf("stored %d shown as %d, want %d", stored, got, want)
		}
	}
}

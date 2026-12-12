package docker

import (
	"context"

	"github.com/tr1gl1de/kindevai/internal/runner/workloads/app"
	"github.com/tr1gl1de/kindevai/internal/runner/workloads/domain"
)

// maxExecOutput bounds what the workload manager reads back from a command in the runner container.
const maxExecOutput = 64 << 10

// Port adapts Engine to the workload manager (app.Engine): commands, processes and logs are the runner
// container's.
type Port struct{ *Engine }

var _ app.Engine = Port{}

// Containers implements app.Engine.
func (p Port) Containers(ctx context.Context, id string) ([]app.Container, error) {
	cs, err := p.Inspect(ctx, id)
	if err != nil {
		return nil, err
	}
	out := make([]app.Container, 0, len(cs))
	for _, c := range cs {
		out = append(out, app.Container{Role: c.Role, Running: c.Running, ExitCode: c.ExitCode, OOMKilled: c.OOMKilled})
	}
	return out, nil
}

// Processes implements app.Engine.
func (p Port) Processes(ctx context.Context, id string) ([]string, error) {
	return p.Engine.Processes(ctx, id, domain.RoleRunner)
}

// Exec implements app.Engine.
func (p Port) Exec(ctx context.Context, id string, cmd, env []string, user string) (int, []byte, error) {
	return p.Engine.Exec(ctx, id, domain.RoleRunner, ExecSpec{Cmd: cmd, Env: env, User: user}, maxExecOutput)
}

// Logs implements app.Engine.
func (p Port) Logs(ctx context.Context, id string, tail, maxBytes int) ([]byte, error) {
	return p.Engine.Logs(ctx, id, domain.RoleRunner, tail, maxBytes)
}

// DindDisk implements app.Engine.
func (p Port) DindDisk(ctx context.Context, id string) (int64, int64, error) {
	return p.Engine.DindDisk(ctx, id)
}

// PruneDind implements app.Engine.
func (p Port) PruneDind(ctx context.Context, id string) error { return p.Engine.PruneDind(ctx, id) }

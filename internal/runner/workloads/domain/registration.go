package domain

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"strings"
)

// Registration with GitHub (KB KIN-A-31 §3.3, owner decision 5): persistent, with --no-default-labels, the token
// only in the environment of config.sh (ACTIONS_RUNNER_INPUT_TOKEN, which the runner's command line parser reads
// for --token) and never in argv, a file or a log.
//
// Where the registration lives (KIN-213 decision): config.sh writes .runner, .credentials and
// .credentials_rsaparams into the runner's root. They are copied into the runner's own config volume
// (kindevai-ghr-<id>-config, Kindevai-labelled, mounted only into the runner container at ConfigDir, mode 0700 for
// the runner user, files 0600), so a recreated container (update, restart after a reboot) keeps its registration
// without the Control Plane. RunnerCmd copies them back before it starts the listener.

// Paths of the registration.
const (
	ConfigDir    = RunnerHome + "/.kindevai"
	VolumeConfig = "config"
	// HoldFile in ConfigDir keeps RunnerCmd from starting the listener (while the agent re-registers or removes).
	HoldFile = ConfigDir + "/hold"
	// RunnerFile is the registration's public part (agentId, names); the credentials stay in the container.
	RunnerFile = ConfigDir + "/.runner"
	// TokenEnvName is where config.sh reads --token from.
	TokenEnvName = "ACTIONS_RUNNER_INPUT_TOKEN" //nolint:gosec // G101: the variable's name, not a credential
)

// The registration files config.sh writes.
var registrationFiles = []string{".runner", ".credentials", ".credentials_rsaparams"}

// runnerScript waits until the runner is registered and not held, restores the registration into the runner's root
// and execs the listener ("$@"), so docker stop's SIGTERM reaches it through the init process.
var runnerScript = strings.Join([]string{
	"cd " + RunnerHome + " || exit 1",
	`while [ ! -s ` + RunnerFile + ` ] || [ -e ` + HoldFile + ` ]; do sleep 1; done`,
	"cp -p " + filesIn(ConfigDir) + " ./ || exit 1",
	`exec "$@"`,
}, "\n")

// registerScript configures the runner (the token comes from the environment) and keeps the files in ConfigDir.
var registerScript = strings.Join([]string{
	"set -e",
	"cd " + RunnerHome,
	"rm -f " + strings.Join(registrationFiles, " "),
	`./config.sh --unattended --replace --disableupdate --no-default-labels --url "$1" --name "$2" --labels "$3" --work "$4"`,
	// .runner last: the runner command starts once it exists (the agent also holds it meanwhile).
	"install -m 0600 .credentials .credentials_rsaparams " + ConfigDir + "/",
	"install -m 0600 .runner " + ConfigDir + "/",
}, "\n")

// unregisterScript removes the registration on GitHub (remove token from the environment) and locally.
var unregisterScript = strings.Join([]string{
	"set -e",
	"cd " + RunnerHome,
	"if [ -s " + RunnerFile + " ]; then cp -p " + filesIn(ConfigDir) + " ./ && ./config.sh remove; fi",
	"rm -f " + filesIn(ConfigDir) + " " + strings.Join(registrationFiles, " "),
}, "\n")

func filesIn(dir string) string {
	out := make([]string, len(registrationFiles))
	for i, f := range registrationFiles {
		out[i] = dir + "/" + f
	}
	return strings.Join(out, " ")
}

// RunnerCmd is the runner container's command: wait for the registration, then exec program (default ./run.sh).
func RunnerCmd(program []string) []string {
	if len(program) == 0 {
		program = []string{"./run.sh"}
	}
	return append([]string{"bash", "-c", runnerScript, "kindevai-runner"}, program...)
}

// Registration is what config.sh needs (no secret).
type Registration struct {
	URL     string // https://github.com/<owner>/<repo>
	Name    string
	Labels  []string
	WorkDir string
}

var (
	repoURLRE = regexp.MustCompile(`^https://github\.com/[A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9_][A-Za-z0-9._-]{0,99}$`)
	ghNameRE  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	labelRE   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,47}$`)
)

// RegisterCmd is the command (as the runner user) that registers the runner; pass the token with TokenEnv.
func RegisterCmd(r Registration) ([]string, error) {
	if !repoURLRE.MatchString(r.URL) || !ghNameRE.MatchString(r.Name) || len(r.Labels) == 0 || len(r.Labels) > 10 ||
		!path.IsAbs(r.WorkDir) || path.Clean(r.WorkDir) != r.WorkDir {
		return nil, fmt.Errorf("%w: registration", ErrInvalidSpec)
	}
	for _, l := range r.Labels {
		if !labelRE.MatchString(l) {
			return nil, fmt.Errorf("%w: label", ErrInvalidSpec)
		}
	}
	return []string{"bash", "-c", registerScript, "kindevai-register", r.URL, r.Name, strings.Join(r.Labels, ","),
		r.WorkDir}, nil
}

// UnregisterCmd is the command (as the runner user) that removes the registration; pass the remove token with
// TokenEnv. A runner that never registered has nothing to remove.
func UnregisterCmd() []string { return []string{"bash", "-c", unregisterScript, "kindevai-unregister"} }

// TokenEnv is the environment carrying a registration or remove token to config.sh.
func TokenEnv(token string) []string { return []string{TokenEnvName + "=" + token} }

// HoldCmd and ReleaseCmd keep RunnerCmd from starting the listener and let it go again.
func HoldCmd() []string { return []string{"touch", HoldFile} }

// ReleaseCmd: see HoldCmd.
func ReleaseCmd() []string { return []string{"rm", "-f", HoldFile} }

// ReadRunnerFileCmd prints the registration's public part (exit status non-zero: not registered).
func ReadRunnerFileCmd() []string { return []string{"cat", RunnerFile} }

// ParseRunnerFile reads GitHub's runner id (agentId) from a .runner file.
func ParseRunnerFile(b []byte) (int64, error) {
	b = bytes.TrimPrefix(b, []byte("\ufeff"))
	var f struct {
		AgentID int64 `json:"agentId"`
	}
	if err := json.Unmarshal(b, &f); err != nil || f.AgentID < 1 {
		return 0, fmt.Errorf("%w: .runner has no agentId", ErrInvalidSpec)
	}
	return f.AgentID, nil
}

// WorkerProcess is the process of a running job (the listener's child).
const WorkerProcess = "Runner.Worker"

// JobRunning reports whether a job runs, given the command lines of the runner container's processes.
func JobRunning(cmdlines []string) bool {
	for _, c := range cmdlines {
		if strings.Contains(c, WorkerProcess) {
			return true
		}
	}
	return false
}

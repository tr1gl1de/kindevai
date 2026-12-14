package protocol

// Pruning repository mirrors (KIN-168, KB KIN-A-16): the Owner asks a runner to delete the mirrors of repositories
// none of its projects uses any more. The Control Plane sends only the repositories to keep (names, never paths);
// the runner decides itself what it deletes: only mirrors under its own runner-data/repos with valid owner/name,
// outside the keep set, without a worktree, workspace record, running preparation or push, and never a
// --repo-seed checkout. It answers with runner.mirrors.prune.result (fire-and-forget: a lost result shows as a
// timed-out prune that the Owner repeats).
const (
	CommandMirrorsPrune    = "mirrors.prune" // body: MirrorsPrune
	TypeMirrorsPruneResult = "runner.mirrors.prune.result"
)

// MaxPruneKeep bounds the keep set of a prune.
const MaxPruneKeep = 1024

// Prune failure codes (MirrorsPruneResult.Code).
const (
	PruneBusy   = "busy"   // another prune is running on the runner
	PruneFailed = "failed" // the runner could not list its mirrors
)

// MirrorsPrune is the body of mirrors.prune: delete the mirrors of repositories outside Keep ("owner/name").
type MirrorsPrune struct {
	PruneID string   `json:"pruneId"`
	Keep    []string `json:"keep"`
}

// MirrorsPruneResult is the payload of runner.mirrors.prune.result. Removed lists the deleted mirrors with the
// space each took (at most MaxMirrors); Skipped counts unused mirrors kept because they were in use.
type MirrorsPruneResult struct {
	PruneID    string        `json:"pruneId"`
	Code       string        `json:"code,omitempty"`
	Removed    []MirrorUsage `json:"removed,omitempty"`
	Skipped    int           `json:"skipped,omitempty"`
	FreedBytes int64         `json:"freedBytes"`
}

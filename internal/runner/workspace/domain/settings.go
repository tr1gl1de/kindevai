package domain

// The repository's agent settings files (KIN-423), read from the base branch's head, never from the attempt's
// worktree: the agent's own edits, and anything a previous attempt left on the work branch, are not trusted as
// settings. settings.local.json is never read. The session context sanitises them (narrow only).
var SettingsPaths = []string{".claude/settings.json", ".codex/config.toml"}

// MaxSettingsFile bounds a settings file read from git; a larger one is reported, not read.
const MaxSettingsFile = 64 << 10

// Reader-side problems of a settings file (the session context's warning codes).
const (
	SettingsTooLarge   = "too_large"
	SettingsNotRegular = "not_regular" // a symlink, a submodule or a tree
	SettingsUnreadable = "unreadable"
)

// SettingsFile is one settings file at a commit. Present false: the commit has no such path. Problem: why Data is not
// there (SettingsTooLarge, SettingsNotRegular, SettingsUnreadable).
type SettingsFile struct {
	Path    string
	Present bool
	Data    []byte
	SHA256  string
	Problem string
}

package domain

// MergeCause says why a merge was refused (KIN-528): what the person reads and what they do next follow from it. It is
// decided from GitHub's status, documented messages and mergeable state; what none of them says is CauseUnknown.
type MergeCause string

// The causes of a refused merge.
const (
	CauseConflict             MergeCause = "conflict"               // it conflicts with the base
	CauseHeadMoved            MergeCause = "head_moved"             // the branch got commits nobody checked
	CauseBaseChanged          MergeCause = "base_changed"           // the pull request targets another branch
	CauseBaseModified         MergeCause = "base_modified"          // the base kept moving while merging
	CauseBehind               MergeCause = "behind"                 // the branch must be up to date with its base
	CauseCheckRequired        MergeCause = "check_required"         // a required status check is missing
	CauseChangesRequested     MergeCause = "changes_requested"      // a reviewer asked for changes
	CauseReviewRequired       MergeCause = "review_required"        // an approving review is missing
	CauseBlocked              MergeCause = "blocked"                // a rule of the repository, GitHub does not say which
	CauseProtectedBranch      MergeCause = "protected_branch"       // GitHub's branch protection does not let the App push to the base
	CauseNotGreen             MergeCause = "not_green"              // a status on the pull request is not green
	CauseDraft                MergeCause = "draft"                  // the pull request is a draft
	CauseClosed               MergeCause = "closed"                 // the pull request is closed
	CauseMergeCommitsDisabled MergeCause = "merge_commits_disabled" // the repository forbids merge commits
	CauseMergeQueue           MergeCause = "merge_queue"            // the branch takes changes through a merge queue
	CauseMergedElsewhere      MergeCause = "merged_elsewhere"       // somebody merged it on GitHub into another branch (KIN-611)
	CausePermission           MergeCause = "permission"             // the GitHub App lacks the right, or is not installed
	CauseUnknown              MergeCause = "unknown"
)

// MergeCauses lists every cause.
var MergeCauses = []MergeCause{CauseConflict, CauseHeadMoved, CauseBaseChanged, CauseBaseModified, CauseBehind,
	CauseCheckRequired, CauseReviewRequired, CauseChangesRequested, CauseBlocked, CauseProtectedBranch, CauseNotGreen, CauseDraft, CauseClosed,
	CauseMergeCommitsDisabled, CauseMergeQueue, CauseMergedElsewhere, CausePermission, CauseUnknown}

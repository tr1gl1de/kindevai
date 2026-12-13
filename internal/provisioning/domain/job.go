package domain

import (
	"fmt"
	"time"
)

// Status is where a provisioning job is.
type Status string

// Job statuses. checking → awaiting_confirmation → installing → succeeded; any non-final status can fail, and
// checking / awaiting_confirmation can be cancelled.
const (
	StatusChecking   Status = "checking"              // connecting and running the read-only preflight
	StatusAwaiting   Status = "awaiting_confirmation" // preflight and plan shown, nothing changed yet
	StatusInstalling Status = "installing"
	StatusSucceeded  Status = "succeeded"
	StatusFailed     Status = "failed"
	StatusCancelled  Status = "cancelled"
)

// Final reports whether the job has ended.
func (s Status) Final() bool {
	return s == StatusSucceeded || s == StatusFailed || s == StatusCancelled
}

// Privilege is how commands get root on the server.
type Privilege string

// Privileges.
const (
	PrivRoot         Privilege = "root"          // logged in as root
	PrivSudo         Privilege = "sudo"          // passwordless sudo
	PrivSudoPassword Privilege = "sudo_password" // sudo with a password, given on stdin (sudo -S)
)

// Failure codes; Message carries the detail (already scrubbed of secrets).
const (
	FailConnect     = "connect_failed"
	FailAuth        = "auth_failed"
	FailHostKey     = "host_key_mismatch"
	FailNoRoot      = "no_root"
	FailPreflight   = "preflight_failed"
	FailInstall     = "install_failed"
	FailExpired     = "expired"     // not confirmed in time; the credentials were dropped
	FailInterrupted = "interrupted" // the Control Plane restarted; the credentials are gone, start again
	FailEnrollment  = "enrollment_failed"
)

// MaxLogLines bounds the install output kept per job.
const MaxLogLines = 200

// Job is one provisioning run on one server. It holds no credential: those stay in the running job's memory.
type Job struct {
	ID         string
	Target     Target
	Auth       AuthMethod
	Privilege  Privilege
	Status     Status
	Preflight  *Preflight
	Plan       *Plan
	ErrorCode  string
	Error      string
	TokenID    string // the enrollment token issued for this job, so the new runner can be recognised
	Log        []string
	CreatedBy  string
	CreatedAt  time.Time
	UpdatedAt  time.Time
	FinishedAt *time.Time
}

// NewJob starts a job in checking.
func NewJob(id string, t Target, auth AuthMethod, by string, now time.Time) Job {
	return Job{ID: id, Target: t, Auth: auth, Status: StatusChecking, CreatedBy: by, CreatedAt: now.UTC(), UpdatedAt: now.UTC()}
}

func (j *Job) need(s ...Status) error {
	for _, x := range s {
		if j.Status == x {
			return nil
		}
	}
	return fmt.Errorf("%w (%s)", ErrJobState, j.Status)
}

// Checked records the preflight and the plan derived from it.
func (j *Job) Checked(p Preflight, priv Privilege, now time.Time) error {
	if err := j.need(StatusChecking); err != nil {
		return err
	}
	pl := NewPlan(p)
	j.Preflight, j.Plan, j.Privilege, j.Status, j.UpdatedAt = &p, &pl, priv, StatusAwaiting, now.UTC()
	return nil
}

// Consent is what the Owner allowed besides the plan itself.
type Consent struct {
	Dangerous    bool // the steps that change the system (packages, Docker)
	DockerAccess bool // the runner's access to Docker, equivalent to root on the server (KIN-317)
}

// Confirm starts the install. A blocked plan cannot be confirmed; what the plan does beyond Kindevai's own files needs
// the Owner's consent to each kind.
func (j *Job) Confirm(c Consent, now time.Time) error {
	if err := j.need(StatusAwaiting); err != nil {
		return err
	}
	if len(j.Plan.Blockers) > 0 {
		return fmt.Errorf("%w: %v", ErrUnsupportedHost, j.Plan.Blockers)
	}
	if j.Plan.Dangerous() && !c.Dangerous {
		return ErrDangerousNotOK
	}
	if j.Plan.GrantsDocker() && !c.DockerAccess {
		return ErrDockerAccessNotOK
	}
	j.Status, j.UpdatedAt = StatusInstalling, now.UTC()
	return nil
}

// Succeed ends an install.
func (j *Job) Succeed(now time.Time) error {
	if err := j.need(StatusInstalling); err != nil {
		return err
	}
	j.end(StatusSucceeded, now)
	return nil
}

// Fail ends a job that has not ended yet.
func (j *Job) Fail(code, msg string, now time.Time) error {
	if j.Status.Final() {
		return fmt.Errorf("%w (%s)", ErrJobState, j.Status)
	}
	j.ErrorCode, j.Error = code, msg
	j.end(StatusFailed, now)
	return nil
}

// Cancel ends a job before the install started.
func (j *Job) Cancel(now time.Time) error {
	if err := j.need(StatusChecking, StatusAwaiting); err != nil {
		return err
	}
	j.end(StatusCancelled, now)
	return nil
}

// AddLog appends a line of install output, keeping the last MaxLogLines.
func (j *Job) AddLog(line string) {
	j.Log = append(j.Log, clean(line))
	if over := len(j.Log) - MaxLogLines; over > 0 {
		j.Log = append([]string(nil), j.Log[over:]...)
	}
}

func (j *Job) end(s Status, now time.Time) {
	t := now.UTC()
	j.Status, j.UpdatedAt, j.FinishedAt = s, t, &t
}

package domain_test

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/alerts/domain"
)

var t0 = time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)

func occ(sev domain.Severity) domain.Occurrence {
	return domain.Occurrence{Kind: domain.KindRunnerUnreachable, Severity: sev, DedupKey: "runner/r1/unreachable",
		Subject: "r1", Details: map[string]string{"runnerId": "r1"}}
}

func TestNewAlertValidates(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		o     domain.Occurrence
		field string
	}{
		"no kind":       {domain.Occurrence{Severity: domain.SeverityWarning, DedupKey: "k"}, "kind"},
		"bad severity":  {domain.Occurrence{Kind: domain.KindStorageLevel, Severity: "loud", DedupKey: "k"}, "severity"},
		"no dedup key":  {domain.Occurrence{Kind: domain.KindStorageLevel, Severity: domain.SeverityWarning}, "dedupKey"},
		"long dedupKey": {domain.Occurrence{Kind: domain.KindStorageLevel, Severity: domain.SeverityWarning, DedupKey: string(make([]byte, 300))}, "dedupKey"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := domain.NewAlert("a1", c.o, t0)
			var ve *domain.ValidationError
			if !errors.As(err, &ve) || ve.Field != c.field {
				t.Fatalf("err = %v, want validation of %s", err, c.field)
			}
		})
	}
	a, err := domain.NewAlert("a1", occ(domain.SeverityCritical), t0)
	if err != nil {
		t.Fatal(err)
	}
	if a.State != domain.StateOpen || a.Occurrences != 1 || !a.FirstSeenAt.Equal(t0) || !a.Active() {
		t.Fatalf("new alert = %+v", a)
	}
}

// AC: OPEN → ACKNOWLEDGED/DISMISSED/RESOLVED; closed alerts do not change again.
func TestAlertTransitions(t *testing.T) {
	t.Parallel()
	type step func(*domain.Alert) error
	ack := func(a *domain.Alert) error { return a.Acknowledge("u1", t0.Add(time.Minute)) }
	dismiss := func(a *domain.Alert) error { return a.Dismiss("u1", t0.Add(time.Minute)) }
	resolve := func(a *domain.Alert) error { return a.Resolve("u1", t0.Add(time.Minute)) }
	cases := []struct {
		name  string
		steps []step
		want  domain.State
		fails bool
	}{
		{"ack", []step{ack}, domain.StateAcknowledged, false},
		{"dismiss", []step{dismiss}, domain.StateDismissed, false},
		{"resolve", []step{resolve}, domain.StateResolved, false},
		{"ack then resolve", []step{ack, resolve}, domain.StateResolved, false},
		{"ack then dismiss", []step{ack, dismiss}, domain.StateDismissed, false},
		{"ack twice", []step{ack, ack}, domain.StateAcknowledged, true},
		{"resolve then ack", []step{resolve, ack}, domain.StateResolved, true},
		{"dismiss then resolve", []step{dismiss, resolve}, domain.StateDismissed, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			a, _ := domain.NewAlert("a1", occ(domain.SeverityWarning), t0)
			var err error
			for _, s := range c.steps {
				err = s(&a)
			}
			if c.fails != errors.Is(err, domain.ErrInvalidTransition) {
				t.Fatalf("err = %v, fails = %v", err, c.fails)
			}
			if a.State != c.want {
				t.Fatalf("state = %s, want %s", a.State, c.want)
			}
		})
	}
}

// AC: dedup/grouping — a repeat of an active alert counts as an occurrence; a higher severity escalates it and
// re-opens an acknowledged alert.
func TestAlertRecur(t *testing.T) {
	t.Parallel()
	a, _ := domain.NewAlert("a1", occ(domain.SeverityWarning), t0)
	later := occ(domain.SeverityWarning)
	later.Details = map[string]string{"runnerId": "r1", "since": "later"}
	if esc, err := a.Recur(later, t0.Add(time.Minute)); esc || err != nil {
		t.Fatal("same severity escalated", err)
	}
	if a.Occurrences != 2 || !a.LastSeenAt.Equal(t0.Add(time.Minute)) || a.Details["since"] != "later" {
		t.Fatalf("after recur = %+v", a)
	}
	if err := a.Acknowledge("u1", t0.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if esc, _ := a.Recur(occ(domain.SeverityCritical), t0.Add(3*time.Minute)); !esc {
		t.Fatal("higher severity did not escalate")
	}
	if a.Severity != domain.SeverityCritical || a.State != domain.StateOpen || a.AckedBy != "" {
		t.Fatalf("escalated = %+v", a)
	}
	if esc, _ := a.Recur(occ(domain.SeverityWarning), t0.Add(4*time.Minute)); esc || a.Severity != domain.SeverityCritical {
		t.Fatalf("lower severity changed the alert: %+v", a)
	}
	if _, err := a.Recur(domain.Occurrence{Kind: domain.KindRunnerUnreachable, Severity: "loud", DedupKey: "k"}, t0); err == nil {
		t.Fatal("invalid occurrence accepted")
	}
}

func TestPreferences(t *testing.T) {
	t.Parallel()
	p := domain.DefaultPreferences("u1")
	for _, ty := range domain.NotificationTypes {
		if !p.Wants(ty) {
			t.Fatalf("default does not want %s", ty)
		}
	}
	if p.Language != domain.LangEN {
		t.Fatalf("default language %q", p.Language)
	}
	p, err := domain.NewPreferences("u1", "ru", []domain.NotificationType{domain.NotifyAlertRaised}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if p.Wants(domain.NotifyAlertRaised) || !p.Wants(domain.NotifyApprovalRequested) || p.Language != domain.LangRU {
		t.Fatalf("prefs = %+v", p)
	}
	var ve *domain.ValidationError
	if _, err := domain.NewPreferences("u1", "de", nil, nil); !errors.As(err, &ve) || ve.Field != "language" {
		t.Fatalf("language err = %v", err)
	}
	if _, err := domain.NewPreferences("u1", "en", []domain.NotificationType{"spam"}, nil); !errors.As(err, &ve) || ve.Field != "disabled" {
		t.Fatalf("type err = %v", err)
	}
}

// KIN-88: an occurrence that asks to notify again (a CLI hold parked) re-notifies and re-opens an acknowledged alert
// though its severity did not rise.
func TestAlertRecurNotifiesWhenAsked(t *testing.T) {
	t.Parallel()
	a, _ := domain.NewAlert("a1", occ(domain.SeverityCritical), t0)
	if err := a.Acknowledge("u1", t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	again := occ(domain.SeverityCritical)
	again.Notify = true
	if esc, err := a.Recur(again, t0.Add(2*time.Minute)); !esc || err != nil {
		t.Fatalf("notify = %v, %v", esc, err)
	}
	if a.State != domain.StateOpen || a.AckedBy != "" || a.Severity != domain.SeverityCritical {
		t.Fatalf("after notify = %+v", a)
	}
	if esc, _ := a.Recur(occ(domain.SeverityCritical), t0.Add(3*time.Minute)); esc {
		t.Fatal("a plain repeat notified")
	}
}

// KIN-88: an alert remembers when its monitor last observed the anomaly (the event's time, not the delivery's), so an
// "anomaly ended" event observed before that does not resolve it; an older occurrence delivered late keeps the newer
// time and details.
func TestAlertObservedAt(t *testing.T) {
	t.Parallel()
	o := occ(domain.SeverityWarning)
	o.ObservedAt = t0
	a, _ := domain.NewAlert("a1", o, t0)
	if !a.ObservedAfter(t0.Add(-time.Second)) || a.ObservedAfter(t0) || a.ObservedAfter(t0.Add(time.Second)) {
		t.Fatalf("observed %v", a.Details)
	}
	if a.ObservedAfter(time.Time{}) {
		t.Fatal("an event without a time must resolve as before")
	}
	newer := occ(domain.SeverityWarning)
	newer.ObservedAt, newer.Details = t0.Add(time.Minute), map[string]string{"runnerId": "r1", "since": "newer"}
	if _, err := a.Recur(newer, t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	older := occ(domain.SeverityWarning)
	older.ObservedAt, older.Details = t0.Add(30*time.Second), map[string]string{"runnerId": "r1", "since": "older"}
	if _, err := a.Recur(older, t0.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if !a.ObservedAfter(t0.Add(59*time.Second)) || a.Details["since"] != "newer" || a.Occurrences != 3 {
		t.Fatalf("a late older occurrence replaced the newer one: %+v", a)
	}
	// An occurrence without a time (an older producer) keeps the alert's observation time.
	if _, err := a.Recur(occ(domain.SeverityWarning), t0.Add(3*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if !a.ObservedAfter(t0.Add(59 * time.Second)) {
		t.Fatalf("an untimed occurrence dropped the observation time: %v", a.Details)
	}
	untimed, _ := domain.NewAlert("a2", occ(domain.SeverityWarning), t0)
	if untimed.ObservedAfter(t0.Add(-time.Hour)) {
		t.Fatal("an alert without an observation time is never newer")
	}
}

// AC (KIN-179): an alert's text names runners and tasks; Refs says which of its IDs are runners and which tasks, so
// the list can show their names instead of raw IDs.
func TestAlertRefs(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		a              domain.Alert
		runners, tasks []string
	}{
		"unreachable runner": {a: domain.Alert{Kind: domain.KindRunnerUnreachable, Subject: "R1"}, runners: []string{"R1"}},
		"egress":             {a: domain.Alert{Kind: domain.KindEgressCheckFailed, Subject: "R1"}, runners: []string{"R1"}},
		"terminal":           {a: domain.Alert{Kind: domain.KindTerminalOpened, Subject: "R1"}, runners: []string{"R1"}},
		"runner disk": {a: domain.Alert{Kind: domain.KindStorageLevel, Subject: "R1/workspaces",
			Details: map[string]string{"machineId": "R1", "role": "workspaces"}}, runners: []string{"R1"}},
		"control plane disk": {a: domain.Alert{Kind: domain.KindStorageLevel, Subject: "control-plane/data",
			Details: map[string]string{"machineId": "control-plane", "role": "data"}}},
		"cli held":     {a: domain.Alert{Kind: domain.KindCLIHeld, Details: map[string]string{"runnerId": "R2"}}, runners: []string{"R2"}},
		"cli limit":    {a: domain.Alert{Kind: domain.KindCLIUsageLimitHit, Details: map[string]string{"runnerId": "R2"}}, runners: []string{"R2"}},
		"cli high":     {a: domain.Alert{Kind: domain.KindCLIUsageHigh, Details: map[string]string{"runnerId": "R2"}}, runners: []string{"R2"}},
		"blocked task": {a: domain.Alert{Kind: domain.KindTaskBlocked, Subject: "T1"}, tasks: []string{"T1"}},
		"ci":           {a: domain.Alert{Kind: domain.KindCIFailed, Subject: "dev"}},
		"no runner id": {a: domain.Alert{Kind: domain.KindCLIHeld, Details: map[string]string{}}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			runners, tasks := c.a.Refs()
			if !slices.Equal(runners, c.runners) || !slices.Equal(tasks, c.tasks) {
				t.Fatalf("Refs() = %q, %q; want %q, %q", runners, tasks, c.runners, c.tasks)
			}
		})
	}
}

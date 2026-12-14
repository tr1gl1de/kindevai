package domain

import (
	"errors"
	"strings"
	"testing"
)

func TestNewProjectFields(t *testing.T) {
	t.Parallel()
	if n, err := NewName("  Платформа AI "); err != nil || n != "Платформа AI" {
		t.Fatalf("NewName = %q, %v", n, err)
	}
	for _, bad := range []string{"", "  ", strings.Repeat("я", 81), "a\nb"} {
		if _, err := NewName(bad); err == nil {
			t.Fatalf("NewName(%q) accepted", bad)
		}
	}
	if s, err := NewSlug(" Web-App "); err != nil || s != "web-app" {
		t.Fatalf("NewSlug = %q, %v", s, err)
	}
	for _, bad := range []string{"a", "-ab", "ab-", "a b", "проект", strings.Repeat("a", 41)} {
		var ve *ValidationError
		if _, err := NewSlug(bad); !errors.As(err, &ve) || ve.Field != "slug" {
			t.Fatalf("NewSlug(%q) = %v", bad, err)
		}
	}
}

func TestParseRole(t *testing.T) {
	t.Parallel()
	for _, ok := range []string{"project_admin", "member"} {
		if _, err := ParseRole(ok); err != nil {
			t.Fatalf("ParseRole(%q): %v", ok, err)
		}
	}
	for _, bad := range []string{"", "owner", "admin", "MEMBER"} {
		if _, err := ParseRole(bad); err == nil {
			t.Fatalf("ParseRole(%q) accepted", bad)
		}
	}
}

func TestAccessPolicy(t *testing.T) {
	t.Parallel()
	owner := Actor{UserID: "o", Owner: true}
	admin := Actor{UserID: "a"}
	member := Actor{UserID: "m"}
	stranger := Actor{UserID: "s"}
	roles := map[string]Role{"a": RoleProjectAdmin, "m": RoleMember}
	access := func(a Actor) Access {
		r, ok := roles[a.UserID]
		return NewAccess(a, r, ok)
	}
	tests := []struct {
		name                        string
		actor                       Actor
		view, manageMembers, create bool
	}{
		{"owner", owner, true, true, true},
		{"project admin", admin, true, false, false}, // MVP: Project Admin does not grant memberships
		{"member", member, true, false, false},
		{"stranger", stranger, false, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			a := access(tt.actor)
			if a.CanView() != tt.view || a.CanManageMembers() != tt.manageMembers || CanCreateProject(tt.actor) != tt.create {
				t.Fatalf("view=%v manage=%v create=%v", a.CanView(), a.CanManageMembers(), CanCreateProject(tt.actor))
			}
		})
	}
}

func TestCanRunAIIsOwnerOrAnyProjectRole(t *testing.T) {
	t.Parallel()
	if !NewAccess(Actor{Owner: true}, "", false).CanRunAI() {
		t.Error("owner")
	}
	for _, r := range []Role{RoleProjectAdmin, RoleMember} {
		if !NewAccess(Actor{UserID: "u"}, r, true).CanRunAI() {
			t.Errorf("%s", r)
		}
	}
	if NewAccess(Actor{UserID: "u"}, "", false).CanRunAI() {
		t.Error("non-member")
	}
}

// KIN-240, owner decision §12-7 (RFC KB KIN-A-34 §11): every project member edits the board; deleting cards,
// columns and settings and starting the agent from a card stay with the Owner and the project admin.
func TestTrackerAccess(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		access                 Access
		edit, manage, runAgent bool
	}{
		"owner":    {NewAccess(Actor{UserID: "o", Owner: true}, "", false), true, true, true},
		"admin":    {NewAccess(Actor{UserID: "a"}, RoleProjectAdmin, true), true, true, true},
		"member":   {NewAccess(Actor{UserID: "m"}, RoleMember, true), true, false, false},
		"outsider": {NewAccess(Actor{UserID: "x"}, "", false), false, false, false},
	} {
		if c.access.CanEditIssues() != c.edit || c.access.CanManageTracker() != c.manage ||
			c.access.CanStartAgent() != c.runAgent {
			t.Errorf("%s: edit %v manage %v run %v", name, c.access.CanEditIssues(), c.access.CanManageTracker(),
				c.access.CanStartAgent())
		}
	}
}

// KIN-384: members start agents only where the Owner said yes; an undecided project keeps what the tag could do before.
func TestCanStartAgent(t *testing.T) {
	t.Parallel()
	on, off := MemberStarts{Decided: true, Enabled: true}, MemberStarts{Decided: true}
	owner, admin := NewAccess(Actor{Owner: true}, "", false), NewAccess(Actor{UserID: "a"}, RoleProjectAdmin, true)
	member, outsider := NewAccess(Actor{UserID: "m"}, RoleMember, true), NewAccess(Actor{UserID: "x"}, "", false)
	for name, c := range map[string]struct {
		access     Access
		start, tag bool
	}{
		"owner, off":             {owner.WithMemberStarts(off), true, true},
		"admin, off":             {admin.WithMemberStarts(off), true, true},
		"member, on":             {member.WithMemberStarts(on), true, true},
		"member, off":            {member.WithMemberStarts(off), false, false},
		"member, undecided":      {member.WithMemberStarts(MemberStarts{}), false, true},
		"member, setting unread": {member, false, true},
		"outsider, on":           {outsider.WithMemberStarts(on), false, false},
		"unknown role, on":       {NewAccess(Actor{UserID: "r"}, "reader", true).WithMemberStarts(on), false, false},
	} {
		if c.access.CanStartAgent() != c.start || c.access.CanStartByTag() != c.tag {
			t.Errorf("%s: start %v tag %v", name, c.access.CanStartAgent(), c.access.CanStartByTag())
		}
		if c.access.CanManageAI() && !c.start {
			t.Errorf("%s: a manager may not start", name)
		}
	}
	if member.WithMemberStarts(on).CanManageAI() || member.WithMemberStarts(on).CanManageTracker() {
		t.Error("starting agents must not make a member a manager")
	}
}

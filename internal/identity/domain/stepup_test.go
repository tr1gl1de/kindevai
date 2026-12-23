package domain_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/identity/domain"
)

func TestNewStepUpScope(t *testing.T) {
	t.Parallel()
	for _, ok := range []string{"terminal:r1", "terminal:Runner_01.a-b", "autonomy:p1"} {
		if _, err := domain.NewStepUpScope(ok); err != nil {
			t.Errorf("NewStepUpScope(%q) = %v, want ok", ok, err)
		}
	}
	for _, bad := range []string{"", "terminal", "terminal:", ":r1", "Terminal:r1", "terminal:r 1", "terminal:r1\n",
		"terminal:" + strings.Repeat("a", 129), "a:b:c", "secrets:all"} {
		if _, err := domain.NewStepUpScope(bad); !errors.Is(err, domain.ErrStepUpScope) {
			t.Errorf("NewStepUpScope(%q) = %v, want ErrStepUpScope", bad, err)
		}
	}
}

func TestStepUpScopeParts(t *testing.T) {
	t.Parallel()
	s, err := domain.NewStepUpScope("terminal:r1")
	if err != nil {
		t.Fatal(err)
	}
	if s.Action() != "terminal" || s.Target() != "r1" {
		t.Fatalf("parts = %q %q", s.Action(), s.Target())
	}
}

func TestStepUpMethods(t *testing.T) {
	t.Parallel()
	cases := []struct {
		available []domain.StepUpMethod
		want      []domain.StepUpMethod
	}{
		{[]domain.StepUpMethod{domain.StepUpTelegram, domain.StepUpPassword}, []domain.StepUpMethod{domain.StepUpPassword, domain.StepUpTelegram}},
		{[]domain.StepUpMethod{domain.StepUpPassword}, []domain.StepUpMethod{domain.StepUpPassword}},
		{[]domain.StepUpMethod{domain.StepUpTelegram}, []domain.StepUpMethod{domain.StepUpTelegram}}, // password-less accounts
		{nil, []domain.StepUpMethod{}},
		{[]domain.StepUpMethod{"carrier-pigeon", domain.StepUpTelegram, domain.StepUpTelegram}, []domain.StepUpMethod{domain.StepUpTelegram}},
		// KIN-152: a passkey is offered first.
		{[]domain.StepUpMethod{domain.StepUpTelegram, domain.StepUpPassword, domain.StepUpPasskey},
			[]domain.StepUpMethod{domain.StepUpPasskey, domain.StepUpPassword, domain.StepUpTelegram}},
	}
	for _, c := range cases {
		if got := domain.StepUpMethods(c.available...); !slices.Equal(got, c.want) {
			t.Errorf("StepUpMethods(%v) = %v, want %v", c.available, got, c.want)
		}
	}
	if !domain.StepUpPassword.Known() || !domain.StepUpPasskey.Known() || domain.StepUpMethod("carrier-pigeon").Known() {
		t.Error("Known() wrong")
	}
}

func TestStepUpGrantUsable(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	scope, _ := domain.NewStepUpScope("terminal:r1")
	g := domain.NewStepUpGrant("g1", []byte("session"), "u1", scope, domain.StepUpPassword, now)
	if !g.ExpiresAt.Equal(now.Add(5 * time.Minute)) {
		t.Fatalf("ExpiresAt = %v, want now+5m", g.ExpiresAt)
	}
	if !g.Usable(now.Add(4 * time.Minute)) {
		t.Fatal("fresh grant not usable")
	}
	if g.Usable(now.Add(5 * time.Minute)) {
		t.Fatal("expired grant usable")
	}
	used := now.Add(time.Minute)
	g.UsedAt = &used
	if g.Usable(now.Add(2 * time.Minute)) {
		t.Fatal("used grant usable")
	}
}

func TestStepUpChallengeDecide(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	scope, _ := domain.NewStepUpScope("terminal:r1")
	fresh := func() domain.StepUpChallenge {
		return domain.NewStepUpChallenge("c1", []byte("session"), "u1", scope, 42, now)
	}
	if c := fresh(); c.State(now) != domain.ChallengePending || !c.ExpiresAt.Equal(now.Add(2*time.Minute)) {
		t.Fatalf("new challenge = %v until %v", c.State(now), c.ExpiresAt)
	}

	c := fresh()
	if err := c.Decide(43, true, now); !errors.Is(err, domain.ErrStepUpForeignUser) {
		t.Fatalf("other Telegram user: %v, want ErrStepUpForeignUser", err)
	}
	if c.State(now) != domain.ChallengePending {
		t.Fatal("a foreign callback changed the challenge")
	}
	if err := c.Decide(42, true, now.Add(time.Minute)); err != nil {
		t.Fatalf("confirm: %v", err)
	}
	if c.State(now) != domain.ChallengeGranted {
		t.Fatalf("state = %v, want granted", c.State(now))
	}
	if err := c.Decide(42, true, now.Add(time.Minute)); !errors.Is(err, domain.ErrStepUpChallengeClosed) {
		t.Fatalf("replayed confirm: %v, want ErrStepUpChallengeClosed", err)
	}

	c = fresh()
	if err := c.Decide(42, false, now); err != nil || c.State(now) != domain.ChallengeDenied {
		t.Fatalf("deny: %v %v", err, c.State(now))
	}

	c = fresh()
	if c.State(now.Add(2*time.Minute)) != domain.ChallengeExpired {
		t.Fatal("challenge not expired after 2 minutes")
	}
	if err := c.Decide(42, true, now.Add(2*time.Minute)); !errors.Is(err, domain.ErrStepUpChallengeClosed) {
		t.Fatalf("late confirm: %v, want ErrStepUpChallengeClosed", err)
	}
}

func TestStepUpCallbackData(t *testing.T) {
	t.Parallel()
	id := strings.Repeat("ab", 16)
	for _, confirm := range []bool{true, false} {
		data := domain.StepUpCallbackData(id, confirm)
		if len(data) > 64 { // Telegram's callback_data limit
			t.Fatalf("callback data %q longer than 64 bytes", data)
		}
		gotID, gotConfirm, ok := domain.ParseStepUpCallbackData(data)
		if !ok || gotID != id || gotConfirm != confirm {
			t.Fatalf("round trip of %q = %q %v %v", data, gotID, gotConfirm, ok)
		}
	}
	for _, bad := range []string{"", "su:", "su:" + id, "su:" + id + ":x", "xx:" + id + ":y", "su:ZZ:y", "su:" + id + ":y:z"} {
		if _, _, ok := domain.ParseStepUpCallbackData(bad); ok {
			t.Errorf("ParseStepUpCallbackData(%q) accepted", bad)
		}
	}
}

func TestNewStepUpChallengeID(t *testing.T) {
	t.Parallel()
	id, err := domain.NewStepUpID(strings.NewReader(strings.Repeat("x", 32)))
	if err != nil {
		t.Fatal(err)
	}
	if len(id) != 32 || strings.ToLower(id) != id {
		t.Fatalf("id = %q, want 32 lowercase hex chars", id)
	}
}

func TestNewStepUpPrompt(t *testing.T) {
	t.Parallel()
	en := domain.NewStepUpPrompt("en", "terminal:r1", "owner", "10.0.0.1")
	if !strings.Contains(en.Text, "open a terminal on machine r1") || !strings.Contains(en.Text, "owner from 10.0.0.1") ||
		en.ConfirmLabel != "Confirm" || en.DenyLabel != "Deny" {
		t.Fatalf("en prompt = %+v", en)
	}
	ru := domain.NewStepUpPrompt("ru", "terminal:r1", "owner", "10.0.0.1")
	if !strings.Contains(ru.Text, "открыть терминал на машине r1") || ru.ConfirmLabel != "Подтвердить" {
		t.Fatalf("ru prompt = %+v", ru)
	}
	// KIN-168: pruning a runner's unused repository mirrors deletes data.
	// KIN-291: the agents' autonomy of a project and of a task.
	for scope, want := range map[domain.StepUpScope][2]string{
		"autonomy:p1":      {"change what the agents of project p1 may do without your approval", "изменить, что агенты проекта p1 делают без вашего одобрения"},
		"autonomy_task:t1": {"stop asking you about every step of task t1", "больше не спрашивать вас о каждом шаге задачи t1"},
		// KIN-384
		"member_starts:p1":         {"let the members of project p1 start agents", "разрешить участникам проекта p1 запускать агентов"},
		"member_starts_notice:all": {"let members start agents in the listed projects", "запускать агентов в перечисленных проектах"},
		// KIN-329
		"read_access:p1": {"let the agents, and so the AI provider, read the code of all repositories of project p1", "читать код всех репозиториев проекта p1"},
	} {
		for i, lang := range []string{"en", "ru"} {
			if p := domain.NewStepUpPrompt(lang, scope, "owner", "x"); !strings.Contains(p.Text, want[i]) {
				t.Errorf("%s prompt (%s) = %q", scope, lang, p.Text)
			}
		}
	}
	if p := domain.NewStepUpPrompt("en", "mirrors_prune:r1", "owner", "x"); !strings.Contains(p.Text, "delete unused repository mirrors on machine r1") {
		t.Fatalf("mirrors_prune prompt = %q", p.Text)
	}
	if p := domain.NewStepUpPrompt("ru", "mirrors_prune:r1", "owner", "x"); !strings.Contains(p.Text, "удалить неиспользуемые зеркала репозиториев на машине r1") {
		t.Fatalf("mirrors_prune prompt (ru) = %q", p.Text)
	}
	// KIN-289: skipping a runner's public IPv4 check.
	if p := domain.NewStepUpPrompt("en", "egress_skip:r1", "owner", "x"); !strings.Contains(p.Text, "skip the public IPv4 check on machine r1") {
		t.Fatalf("egress_skip prompt = %q", p.Text)
	}
	if p := domain.NewStepUpPrompt("ru", "egress_unskip:r1", "owner", "x"); !strings.Contains(p.Text, "снова включить проверку внешнего IPv4 на машине r1") {
		t.Fatalf("egress_unskip prompt (ru) = %q", p.Text)
	}
	// KIN-210: installing on a server over SSH.
	if p := domain.NewStepUpPrompt("en", "provision:j1", "owner", "x"); !strings.Contains(p.Text, "install Docker and the Kindevai program on a server over SSH (job j1)") {
		t.Fatalf("provision prompt = %q", p.Text)
	}
	if p := domain.NewStepUpPrompt("ru", "provision:j1", "owner", "x"); !strings.Contains(p.Text, "установить Docker и программу Kindevai") {
		t.Fatalf("provision prompt (ru) = %q", p.Text)
	}
	if pw := domain.NewStepUpPrompt("en", "account:password", "owner", "x"); !strings.Contains(pw.Text, "set a password for account owner") {
		t.Fatalf("account:password prompt = %q", pw.Text)
	}
	if pw := domain.NewStepUpPrompt("ru", "account:password", "owner", "x"); !strings.Contains(pw.Text, "задать пароль") {
		t.Fatalf("account:password prompt (ru) = %q", pw.Text)
	}
	if pk := domain.NewStepUpPrompt("en", "passkey:register", "owner", "x"); !strings.Contains(pk.Text, "add a passkey to account owner") {
		t.Fatalf("passkey:register prompt = %q", pk.Text)
	}
	if pk := domain.NewStepUpPrompt("ru", "passkey:register", "owner", "x"); !strings.Contains(pk.Text, "добавить ключ доступа") {
		t.Fatalf("passkey:register prompt (ru) = %q", pk.Text)
	}
	// KIN-177: a Mini App passkey removal names the action in the Telegram confirmation.
	if p := domain.NewStepUpPrompt("en", "review:revoke_all", "owner", "x"); !strings.Contains(p.Text, "revoke everything selected in the security review") { // KIN-199
		t.Errorf("review prompt = %q", p.Text)
	}
	if p := domain.NewStepUpPrompt("ru", "review:revoke_all", "owner", "x"); !strings.Contains(p.Text, "отозвать всё выбранное в проверке безопасности") {
		t.Errorf("review prompt (ru) = %q", p.Text)
	}
	if pk := domain.NewStepUpPrompt("en", "passkey:revoke", "owner", "x"); !strings.Contains(pk.Text, "remove a passkey from account owner") {
		t.Fatalf("passkey:revoke prompt = %q", pk.Text)
	}
	if pk := domain.NewStepUpPrompt("ru", "passkey:revoke", "owner", "x"); !strings.Contains(pk.Text, "удалить ключ доступа") {
		t.Fatalf("passkey:revoke prompt (ru) = %q", pk.Text)
	}
	// KIN-176: ending other sessions from the Mini App names the action too.
	if p := domain.NewStepUpPrompt("en", "sessions:revoke", "owner", "x"); !strings.Contains(p.Text, "sign out other sessions of account owner") {
		t.Fatalf("sessions:revoke prompt = %q", p.Text)
	}
	if p := domain.NewStepUpPrompt("ru", "sessions:revoke", "owner", "x"); !strings.Contains(p.Text, "завершить другие сеансы учётной записи owner") {
		t.Fatalf("sessions:revoke prompt (ru) = %q", p.Text)
	}
	if other := domain.NewStepUpPrompt("de", "secrets:all", "owner", "x"); !strings.Contains(other.Text, "action secrets:all") {
		t.Fatalf("fallback prompt = %+v", other)
	}
}

// KIN-441: every newly guarded action is named in the Telegram prompt (EN and RU), never the generic "action <scope>".
func TestNewStepUpPromptGuardedEndpoints(t *testing.T) {
	t.Parallel()
	for scope, want := range map[domain.StepUpScope][2]string{
		"approval:a1.0123abcd":                {"approve the L2 plan of approval a1", "одобрить план уровня L2 (одобрение a1)"},
		"enrollment_token:create":             {"create a token that connects a machine", "создать токен подключения машины"},
		"enrollment_token_revoke:k1":          {"revoke machine connection token k1", "отозвать токен подключения машины k1"},
		"runner_revoke:r1":                    {"revoke machine r1", "отозвать машину r1"},
		"repository_remove:p1.r1":             {"remove repository r1 from project p1", "удалить репозиторий r1 из проекта p1"},
		"integration_remove:youtrack":         {"disconnect the YouTrack integration", "отключить интеграцию YouTrack"},
		"integration_secret:github":           {"change the GitHub credentials", "изменить учётные данные GitHub"},
		"integration_secret:youtrack_webhook": {"change the YouTrack webhook credentials", "изменить учётные данные YouTrack webhook"},
		"integration_secret:telegram":         {"change the Telegram bot credentials", "изменить учётные данные Telegram-бота"},
		"user_create:new":                     {"create a user account", "создать учётную запись пользователя"},
		"user_disable:u1":                     {"disable user account u1", "отключить учётную запись u1"},
		"user_enable:u1":                      {"enable user account u1 again", "снова включить учётную запись u1"},
		"user_password_reset:u1":              {"reset the password of user account u1", "сбросить пароль учётной записи u1"},
		"member_role:p1.bob":                  {"change the role of bob in project p1", "изменить роль bob в проекте p1"},
		// A login with dots stays whole; a digest target names nothing.
		"member_role:p1.bob.smith":                            {"change the role of bob.smith in project p1", "изменить роль bob.smith в проекте p1"},
		"member_role:sha256-0123456789abcdef0123456789abcdef": {"change the role of … in project …", "изменить роль … в проекте …"},
		"approval_critical:a1.0123abcd":                       {"approve the L3 plan of approval a1", "одобрить план уровня L3 (одобрение a1)"},
		"runner_approve:r1":                                   {"approve machine r1 and let it work for the chosen projects", "одобрить машину r1 для выбранных проектов"},
		"runner_projects:r1":                                  {"change which projects machine r1 works for", "изменить проекты, для которых работает машина r1"},
		"repository_add:p1":                                   {"add repositories to project p1", "добавить репозитории в проект p1"},
		"repository_update:p1.r1":                             {"change the settings of repository r1 in project p1", "изменить настройки репозитория r1 в проекте p1"},
		"risk_policy:p1":                                      {"change the risk policy of project p1", "изменить политику рисков проекта p1"},
		"merge_without_ci:t1":                                 {"merge task t1 into dev without CI checks", "слить задачу t1 в dev без проверок CI"},
		// KIN-452: the remaining security settings.
		"network_profile:new":           {"create a network profile", "создать сетевой профиль"},
		"network_profile:np1":           {"change network profile np1", "изменить сетевой профиль np1"},
		"network_profile_delete:np1":    {"delete network profile np1", "удалить сетевой профиль np1"},
		"network_assignment:system":     {"change which network profile applies to everything", "изменить сетевой профиль для всей установки"},
		"network_assignment:runner.r1":  {"change which network profile applies to machine r1", "изменить сетевой профиль для машины r1"},
		"network_assignment:project.p1": {"change which network profile applies to project p1", "изменить сетевой профиль для проекта p1"},
		"network_assignment:role.codex": {"change which network profile applies to the AI program codex", "изменить сетевой профиль для программы ИИ codex"},
		"agent_resume:claude":           {"turn the AI program claude on again for all projects (this lifts an emergency stop)", "снова включить программу ИИ claude для всех проектов (это снимает аварийную остановку)"},
		"ghrunners_policy:n1":           {"weaken the resource protection of machine n1", "ослабить защиту ресурсов машины n1"},
		"telegram:link":                 {"link Telegram to account owner", "привязать Telegram к учётной записи owner"},
		"agent_switch:p1.codex":         {"turn on the AI program codex in project p1", "включить программу ИИ codex в проекте p1"},
		"agent_binding:coder":           {"change which AI program and model the coder role uses in all projects", "изменить программу ИИ и модель роли coder во всех проектах"},
		"agent_binding:p1.reviewer":     {"change which AI program and model the reviewer role uses in project p1", "изменить программу ИИ и модель роли reviewer в проекте p1"},
		"youtrack_bind:p1":              {"link project p1 to a YouTrack project", "связать проект p1 с проектом YouTrack"},
		"youtrack_trigger:p1":           {"change the YouTrack tag that starts agents in project p1", "изменить тег YouTrack, который запускает агентов в проекте p1"},
		"youtrack_autoplan:p1":          {"let YouTrack issues of project p1 go to the AI planner at once", "сразу отправлять задачи YouTrack проекта p1 ИИ-планировщику"},
		"youtrack_states:p1":            {"change which YouTrack states project p1 sets", "изменить, какие состояния YouTrack ставит проект p1"},
		"youtrack_user_link:u1":         {"link a YouTrack login to account u1: its issues run with that account's permissions", "связать логин YouTrack с учётной записью u1: её задачи будут выполняться с правами этой записи"},
		"youtrack_user_unlink:u1":       {"unlink the YouTrack login of account u1", "отвязать логин YouTrack от учётной записи u1"},
		"board_access:p1":               {"show the YouTrack board of project p1 to all its members", "показать доску YouTrack проекта p1 всем его участникам"},
		"ghrunners_critical_apps:n1":    {"mark machine n1 as having no critical applications", "отметить, что на машине n1 нет критичных приложений"},
		"maintenance:off":               {"turn maintenance mode off", "выключить режим обслуживания"},
		"telegram:unlink":               {"unlink Telegram from account owner", "отвязать Telegram от учётной записи owner"},
		"invitation_create:p1":          {"create an invitation to project p1", "создать приглашение в проект p1"},
		"invitation_revoke:i1":          {"revoke invitation i1", "отозвать приглашение i1"},
	} {
		for i, lang := range []string{"en", "ru"} {
			if p := domain.NewStepUpPrompt(lang, scope, "owner", "x"); !strings.Contains(p.Text, want[i]) {
				t.Errorf("%s prompt (%s) = %q, want %q", scope, lang, p.Text, want[i])
			}
		}
	}
}

// KIN-452 review: the telegram action names link and unlink explicitly; any other target gets the generic wording.
func TestTelegramPromptIsExplicit(t *testing.T) {
	t.Parallel()
	if p := domain.NewStepUpPrompt("en", "telegram:other", "owner", "x"); !strings.Contains(p.Text, "action telegram:other") {
		t.Fatalf("telegram:other prompt = %q", p.Text)
	}
}

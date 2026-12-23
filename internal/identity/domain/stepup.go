package domain

import (
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/stepupscope"
)

// Step-up confirmation (KIN-137): a dangerous Owner action (e.g. opening a runner terminal) needs a fresh proof of
// presence on top of the session — one of the user's passkeys (KIN-152), the account password typed again, or a
// button pressed in the user's linked Telegram chat. A successful proof becomes a grant bound to the session and one action scope, valid for
// StepUpGrantTTL and usable once. Mini App initData alone is never a step-up.
const (
	StepUpGrantTTL     = 5 * time.Minute
	StepUpChallengeTTL = 2 * time.Minute
)

// Step-up errors.
var (
	ErrStepUpScope            = errors.New("invalid step-up scope")
	ErrStepUpRequired         = errors.New("step-up confirmation required")
	ErrStepUpMethodNotAllowed = errors.New("step-up method not available for this account")
	ErrStepUpForeignUser      = errors.New("callback from another Telegram user")
	ErrStepUpChallengeClosed  = errors.New("step-up challenge is no longer pending")
	// ErrStepUpScopeUnregistered is an ErrStepUpScope whose action is missing from the policy registry: a bug in
	// the guarded endpoint, not a user error (KIN-440).
	ErrStepUpScopeUnregistered = fmt.Errorf("%w: action is not in the step-up registry", ErrStepUpScope)
)

// StepUpMethod is how the user proves presence. The set is open: a new method (e.g. a passkey) is a new constant
// in stepUpMethodOrder plus its availability check and its confirm endpoint branch; grants store the method as
// plain text, so no schema change is needed.
type StepUpMethod string

const (
	StepUpPasskey  StepUpMethod = "passkey" // KIN-152: a WebAuthn assertion with user verification
	StepUpPassword StepUpMethod = "password"
	StepUpTelegram StepUpMethod = "telegram"
)

// stepUpMethodOrder is the order methods are offered in: a passkey first (phishing-resistant and one touch), then
// the password, then Telegram — which stays the fallback where WebAuthn is missing (e.g. the Mini App WebView).
var stepUpMethodOrder = []StepUpMethod{StepUpPasskey, StepUpPassword, StepUpTelegram}

// Known reports whether m is a step-up method this version implements.
func (m StepUpMethod) Known() bool { return slices.Contains(stepUpMethodOrder, m) }

// StepUpMethods returns the known methods among available in their canonical order, without duplicates. The app
// decides availability per account: password when it has one, telegram when a Telegram account is linked and the
// bot can reach it — so password-less accounts have Telegram only.
func StepUpMethods(available ...StepUpMethod) []StepUpMethod {
	m := []StepUpMethod{}
	for _, x := range stepUpMethodOrder {
		if slices.Contains(available, x) {
			m = append(m, x)
		}
	}
	return m
}

// StepUpScope names the action a grant allows: "<action>:<target>", e.g. "terminal:<runner id>".
type StepUpScope string

var scopeRe = regexp.MustCompile(`^[a-z][a-z_]{0,31}:[A-Za-z0-9._-]{1,128}$`)

// NewStepUpScope validates a scope: well formed and its action registered with a tier (stepup_policy.go).
func NewStepUpScope(s string) (StepUpScope, error) {
	if !scopeRe.MatchString(s) {
		return "", ErrStepUpScope
	}
	sc := StepUpScope(s)
	if _, ok := StepUpActionTier(sc.Action()); !ok {
		return "", ErrStepUpScopeUnregistered
	}
	return sc, nil
}

// Action is the part before the colon.
func (s StepUpScope) Action() string { a, _, _ := strings.Cut(string(s), ":"); return a }

// Target is the part after the colon.
func (s StepUpScope) Target() string { _, t, _ := strings.Cut(string(s), ":"); return t }

// NewStepUpID returns a random 128-bit id as lowercase hex (it travels in Telegram callback data, which must stay
// short and is stored in the inbox, whose redaction leaves single-case hex alone).
func NewStepUpID(rnd io.Reader) (string, error) {
	var b [16]byte
	if _, err := io.ReadFull(rnd, b[:]); err != nil {
		return "", fmt.Errorf("generating step-up id: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

// StepUpGrant allows an action of Scope from the session with token hash SessionHash: once for a dangerous scope,
// or any sensitive action for the reuse window for a sensitive one (KIN-440, stepup_policy.go).
type StepUpGrant struct {
	ID          string
	SessionHash []byte
	UserID      string
	Scope       StepUpScope
	Method      StepUpMethod
	CreatedAt   time.Time
	ExpiresAt   time.Time
	UsedAt      *time.Time
}

// NewStepUpGrant creates a grant valid for StepUpGrantTTL from now.
func NewStepUpGrant(id string, sessionHash []byte, userID string, scope StepUpScope, m StepUpMethod, now time.Time) StepUpGrant {
	return StepUpGrant{ID: id, SessionHash: sessionHash, UserID: userID, Scope: scope, Method: m, CreatedAt: now,
		ExpiresAt: now.Add(StepUpGrantTTL)}
}

// Usable reports whether the grant is unused and not expired at now.
func (g StepUpGrant) Usable(now time.Time) bool { return g.UsedAt == nil && now.Before(g.ExpiresAt) }

// ChallengeState is the state of a Telegram step-up challenge.
type ChallengeState string

const (
	ChallengePending ChallengeState = "pending"
	ChallengeGranted ChallengeState = "granted"
	ChallengeDenied  ChallengeState = "denied"
	ChallengeExpired ChallengeState = "expired"
)

// StepUpChallenge is a pending Telegram confirmation: only a callback from TelegramID decides it.
type StepUpChallenge struct {
	ID          string
	SessionHash []byte
	UserID      string
	Scope       StepUpScope
	TelegramID  int64
	CreatedAt   time.Time
	ExpiresAt   time.Time
	Decision    ChallengeState // pending until Decide; then granted or denied
	DecidedAt   *time.Time
}

// NewStepUpChallenge creates a challenge valid for StepUpChallengeTTL from now.
func NewStepUpChallenge(id string, sessionHash []byte, userID string, scope StepUpScope, telegramID int64, now time.Time) StepUpChallenge {
	return StepUpChallenge{ID: id, SessionHash: sessionHash, UserID: userID, Scope: scope, TelegramID: telegramID,
		CreatedAt: now, ExpiresAt: now.Add(StepUpChallengeTTL), Decision: ChallengePending}
}

// State is the challenge's state at now.
func (c StepUpChallenge) State(now time.Time) ChallengeState {
	if c.Decision == ChallengePending && !now.Before(c.ExpiresAt) {
		return ChallengeExpired
	}
	return c.Decision
}

// Decide records the answer of Telegram user from. A callback from anyone but the challenged user is refused and
// leaves the challenge pending; a decided or expired challenge cannot be decided again (no replay).
func (c *StepUpChallenge) Decide(from int64, confirm bool, now time.Time) error {
	if from != c.TelegramID {
		return ErrStepUpForeignUser
	}
	if c.State(now) != ChallengePending {
		return ErrStepUpChallengeClosed
	}
	c.Decision = ChallengeDenied
	if confirm {
		c.Decision = ChallengeGranted
	}
	c.DecidedAt = &now
	return nil
}

const callbackPrefix = "su:"

var stepUpIDRe = regexp.MustCompile(`^[0-9a-f]{32}$`)

// StepUpCallbackData is the Telegram inline button payload for challenge id: "su:<id>:y" or "su:<id>:n".
func StepUpCallbackData(id string, confirm bool) string {
	if confirm {
		return callbackPrefix + id + ":y"
	}
	return callbackPrefix + id + ":n"
}

// ParseStepUpCallbackData reverses StepUpCallbackData; ok is false for any other payload.
func ParseStepUpCallbackData(data string) (id string, confirm, ok bool) {
	rest, found := strings.CutPrefix(data, callbackPrefix)
	if !found {
		return "", false, false
	}
	id, answer, found := strings.Cut(rest, ":")
	if !found || !stepUpIDRe.MatchString(id) {
		return "", false, false
	}
	switch answer {
	case "y":
		return id, true, true
	case "n":
		return id, false, true
	}
	return "", false, false
}

// IsStepUpCallbackData reports whether data is meant for step-up (cheap filter for the Telegram update poller).
func IsStepUpCallbackData(data string) bool { return strings.HasPrefix(data, callbackPrefix) }

// StepUpPrompt is the Telegram confirmation message of a challenge.
type StepUpPrompt struct {
	Text, ConfirmLabel, DenyLabel string
}

// NewStepUpPrompt words the confirmation for scope in lang ("ru" or English), naming who asked and from where so
// that a request the user did not make stands out.
func NewStepUpPrompt(lang string, scope StepUpScope, login, client string) StepUpPrompt {
	ru := lang == "ru"
	var what string
	switch {
	case scope.Action() == "terminal" && ru:
		what = "открыть терминал на машине " + scope.Target()
	case scope.Action() == "terminal":
		what = "open a terminal on machine " + scope.Target()
	case scope.Action() == "autonomy" && ru: // KIN-291
		what = "изменить, что агенты проекта " + scope.Target() + " делают без вашего одобрения"
	case scope.Action() == "autonomy":
		what = "change what the agents of project " + scope.Target() + " may do without your approval"
	case scope.Action() == "autonomy_task" && ru:
		what = "больше не спрашивать вас о каждом шаге задачи " + scope.Target()
	case scope.Action() == "autonomy_task":
		what = "stop asking you about every step of task " + scope.Target()
	case scope.Action() == "member_starts" && ru: // KIN-384
		what = "разрешить участникам проекта " + scope.Target() + " запускать агентов"
	case scope.Action() == "member_starts":
		what = "let the members of project " + scope.Target() + " start agents"
	case scope.Action() == "member_starts_notice" && ru:
		what = "разрешить участникам запускать агентов в перечисленных проектах"
	case scope.Action() == "member_starts_notice":
		what = "let members start agents in the listed projects"
	case scope.Action() == "read_access" && ru: // KIN-329
		what = "разрешить агентам, а значит и провайдеру ИИ, читать код всех репозиториев проекта " + scope.Target()
	case scope.Action() == "read_access":
		what = "let the agents, and so the AI provider, read the code of all repositories of project " + scope.Target()
	case scope.Action() == "egress_skip" && ru: // KIN-289
		what = "отключить проверку внешнего IPv4 на машине " + scope.Target()
	case scope.Action() == "egress_skip":
		what = "skip the public IPv4 check on machine " + scope.Target()
	case scope.Action() == "egress_unskip" && ru:
		what = "снова включить проверку внешнего IPv4 на машине " + scope.Target()
	case scope.Action() == "egress_unskip":
		what = "check the public IPv4 on machine " + scope.Target() + " again"
	case scope.Action() == "mirrors_prune" && ru: // KIN-168
		what = "удалить неиспользуемые зеркала репозиториев на машине " + scope.Target()
	case scope.Action() == "mirrors_prune":
		what = "delete unused repository mirrors on machine " + scope.Target()
	case scope.Action() == "account" && scope.Target() == "password" && ru:
		what = "задать пароль для учётной записи " + login
	case scope.Action() == "account" && scope.Target() == "password":
		what = "set a password for account " + login
	case scope.Action() == "passkey" && scope.Target() == "register" && ru: // KIN-171
		what = "добавить ключ доступа для учётной записи " + login
	case scope.Action() == "passkey" && scope.Target() == "register":
		what = "add a passkey to account " + login
	case scope.Action() == "passkey" && scope.Target() == "revoke" && ru: // KIN-177
		what = "удалить ключ доступа учётной записи " + login
	case scope.Action() == "passkey" && scope.Target() == "revoke":
		what = "remove a passkey from account " + login
	case scope.Action() == "sessions" && scope.Target() == "revoke" && ru: // KIN-176
		what = "завершить другие сеансы учётной записи " + login
	case scope.Action() == "sessions" && scope.Target() == "revoke":
		what = "sign out other sessions of account " + login
	case scope.Action() == "review" && scope.Target() == "revoke_all" && ru: // KIN-199
		what = "отозвать всё выбранное в проверке безопасности"
	case scope.Action() == "review" && scope.Target() == "revoke_all":
		what = "revoke everything selected in the security review"
	case scope.Action() == "provision" && ru: // KIN-210
		what = "установить Docker и программу Kindevai на сервер по SSH (задание " + scope.Target() + ")"
	case scope.Action() == "provision":
		what = "install Docker and the Kindevai program on a server over SSH (job " + scope.Target() + ")"
	case scope.Action() == "github_app" && ru: // KIN-280
		what = "создать приложение GitHub и подключить его к Kindevai (подключённое раньше будет заменено)"
	case scope.Action() == "github_app":
		what = "create a GitHub App and connect it to Kindevai (an App connected before is replaced)"
	case guardedPrompt(scope, login, ru) != "": // KIN-441, KIN-452
		what = guardedPrompt(scope, login, ru)
	case ru:
		what = "действие " + string(scope)
	default:
		what = "action " + string(scope)
	}
	if ru {
		return StepUpPrompt{
			Text: "Подтвердите: " + what + "?\nЗапрос от " + login + " с адреса " + client + ". Действует 2 минуты. " +
				"Если это были не вы, нажмите «Отклонить» и смените пароль.",
			ConfirmLabel: "Подтвердить", DenyLabel: "Отклонить",
		}
	}
	return StepUpPrompt{
		Text: "Confirm: " + what + "?\nRequested by " + login + " from " + client + ". Valid for 2 minutes. " +
			"If this was not you, press Deny and change your password.",
		ConfirmLabel: "Confirm", DenyLabel: "Deny",
	}
}

// integrationNames are the display names of integration_* scope targets (KIN-441).
var integrationNames = map[string][2]string{
	"youtrack":         {"YouTrack", "YouTrack"},
	"youtrack_webhook": {"YouTrack webhook", "YouTrack webhook"},
	"github":           {"GitHub", "GitHub"},
	"telegram":         {"Telegram bot", "Telegram-бота"},
}

// guardedPrompt words the actions guarded in KIN-441 (EN, or RU when ru); "" for any other scope. Two-part targets
// come from stepupscope.Target ("<id>.<rest>": approval and plan hash, project and repository, project and login); a
// digest target names nothing, so its wording leaves the names out.
func guardedPrompt(scope StepUpScope, login string, ru bool) string {
	t := scope.Target()
	a, b, hashed := stepupscope.Split(t)
	lang := 0
	if ru {
		lang = 1
	}
	integration := integrationNames[t][lang]
	if integration == "" {
		integration = t
	}
	if hashed {
		t, a, b = "…", "…", "…"
	}
	words := map[string][2]string{
		"approval":                {"approve the L2 plan of approval " + a, "одобрить план уровня L2 (одобрение " + a + ")"},
		"approval_critical":       {"approve the L3 plan of approval " + a, "одобрить план уровня L3 (одобрение " + a + ")"},
		"decision":                {"answer the agent's question " + a + " of an L2 task with option " + b, "ответить на вопрос агента " + a + " (задача уровня L2) вариантом " + b},
		"decision_critical":       {"answer the agent's question " + a + " of an L3 task with option " + b, "ответить на вопрос агента " + a + " (задача уровня L3) вариантом " + b},
		"enrollment_token":        {"create a token that connects a machine", "создать токен подключения машины"},
		"enrollment_token_revoke": {"revoke machine connection token " + t, "отозвать токен подключения машины " + t},
		"runner_revoke":           {"revoke machine " + t, "отозвать машину " + t},
		"runner_approve":          {"approve machine " + t + " and let it work for the chosen projects", "одобрить машину " + t + " для выбранных проектов"},
		"runner_projects":         {"change which projects machine " + t + " works for", "изменить проекты, для которых работает машина " + t},
		"repository_add":          {"add repositories to project " + t, "добавить репозитории в проект " + t},
		"repository_update":       {"change the settings of repository " + b + " in project " + a, "изменить настройки репозитория " + b + " в проекте " + a},
		"repository_remove":       {"remove repository " + b + " from project " + a, "удалить репозиторий " + b + " из проекта " + a},
		"risk_policy":             {"change the risk policy of project " + t, "изменить политику рисков проекта " + t},
		"merge_without_ci":        {"merge task " + t + " into dev without CI checks", "слить задачу " + t + " в dev без проверок CI"},
		"integration_remove":      {"disconnect the " + integration + " integration", "отключить интеграцию " + integration},
		"integration_secret":      {"change the " + integration + " credentials", "изменить учётные данные " + integration},
		"user_create":             {"create a user account", "создать учётную запись пользователя"},
		"user_disable":            {"disable user account " + t, "отключить учётную запись " + t},
		"user_enable":             {"enable user account " + t + " again", "снова включить учётную запись " + t},
		"user_password_reset":     {"reset the password of user account " + t, "сбросить пароль учётной записи " + t},
		"member_role":             {"change the role of " + b + " in project " + a, "изменить роль " + b + " в проекте " + a},
	}
	if w, ok := words[scope.Action()]; ok {
		return w[lang]
	}
	return settingsPrompt(scope.Action(), t, a, b, login, lang)
}

// settingsPrompt words the security settings guarded in KIN-452 (lang 0 EN, 1 RU); "" for any other action. t is
// the whole target, a and b its two parts ("…" for a digest).
func settingsPrompt(action, t, a, b, login string, lang int) string {
	pick := func(en, ru string) string { return [2]string{en, ru}[lang] }
	switch action {
	case "network_profile":
		if t == "new" {
			return pick("create a network profile", "создать сетевой профиль")
		}
		return pick("change network profile "+t, "изменить сетевой профиль "+t)
	case "network_profile_delete":
		return pick("delete network profile "+t, "удалить сетевой профиль "+t)
	case "network_assignment":
		switch a {
		case "system":
			return pick("change which network profile applies to everything", "изменить сетевой профиль для всей установки")
		case "runner":
			return pick("change which network profile applies to machine "+b, "изменить сетевой профиль для машины "+b)
		case "project":
			return pick("change which network profile applies to project "+b, "изменить сетевой профиль для проекта "+b)
		case "role":
			return pick("change which network profile applies to the AI program "+b, "изменить сетевой профиль для программы ИИ "+b)
		}
		return pick("change a network profile assignment", "изменить назначение сетевого профиля")
	case "agent_resume":
		return pick("turn the AI program "+t+" on again for all projects (this lifts an emergency stop)",
			"снова включить программу ИИ "+t+" для всех проектов (это снимает аварийную остановку)")
	case "agent_switch":
		return pick("turn on the AI program "+b+" in project "+a, "включить программу ИИ "+b+" в проекте "+a)
	case "ghrunners_policy":
		return pick("weaken the resource protection of machine "+t, "ослабить защиту ресурсов машины "+t)
	case "agent_binding":
		if b == "" {
			return pick("change which AI program and model the "+a+" role uses in all projects", "изменить программу ИИ и модель роли "+a+" во всех проектах")
		}
		return pick("change which AI program and model the "+b+" role uses in project "+a, "изменить программу ИИ и модель роли "+b+" в проекте "+a)
	case "youtrack_bind":
		return pick("link project "+t+" to a YouTrack project", "связать проект "+t+" с проектом YouTrack")
	case "youtrack_trigger":
		return pick("change the YouTrack tag that starts agents in project "+t, "изменить тег YouTrack, который запускает агентов в проекте "+t)
	case "youtrack_autoplan":
		return pick("let YouTrack issues of project "+t+" go to the AI planner at once", "сразу отправлять задачи YouTrack проекта "+t+" ИИ-планировщику")
	case "youtrack_states":
		return pick("change which YouTrack states project "+t+" sets", "изменить, какие состояния YouTrack ставит проект "+t)
	case "youtrack_user_link":
		return pick("link a YouTrack login to account "+t+": its issues run with that account's permissions",
			"связать логин YouTrack с учётной записью "+t+": её задачи будут выполняться с правами этой записи")
	case "youtrack_user_unlink":
		return pick("unlink the YouTrack login of account "+t, "отвязать логин YouTrack от учётной записи "+t)
	case "board_access":
		return pick("show the YouTrack board of project "+t+" to all its members", "показать доску YouTrack проекта "+t+" всем его участникам")
	case "ghrunners_critical_apps":
		return pick("mark machine "+t+" as having no critical applications", "отметить, что на машине "+t+" нет критичных приложений")
	case "maintenance":
		return pick("turn maintenance mode off", "выключить режим обслуживания")
	case "telegram":
		switch t {
		case "unlink":
			return pick("unlink Telegram from account "+login, "отвязать Telegram от учётной записи "+login)
		case "link":
			return pick("link Telegram to account "+login, "привязать Telegram к учётной записи "+login)
		}
	case "invitation_create":
		return pick("create an invitation to project "+t, "создать приглашение в проект "+t)
	case "invitation_revoke":
		return pick("revoke invitation "+t, "отозвать приглашение "+t)
	}
	return ""
}

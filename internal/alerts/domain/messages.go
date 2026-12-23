package domain

import (
	"fmt"
	"strings"
	"unicode"
)

// Telegram notification texts. They are built only from the fields named here (ids, levels, numbers, short
// codes), each clipped and stripped of control characters, so a message stays far below Telegram's 4096-character
// limit and no other payload value can reach a chat.

// maxField is the most runes a single interpolated value contributes to a message.
const maxField = 120

// clip makes an interpolated value safe for a chat message: no control characters, at most maxField runes.
func clip(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	if r := []rune(s); len(r) > maxField {
		s = string(r[:maxField-1]) + "…"
	}
	return s
}

// ApprovalNotice is what a pending-approval notification says.
type ApprovalNotice struct {
	ApprovalID, TaskID, Project, Risk, Reason string
	Scope                                     string // execute (a plan) or integrate_dev (the merge into dev, KIN-106)
}

// ScopeIntegrateDev is the scope of an approval of the merge into dev.
const ScopeIntegrateDev = "integrate_dev"

var severityLabel = map[Language]map[Severity]string{
	LangEN: {SeverityInfo: "Info", SeverityWarning: "Warning", SeverityCritical: "Critical"},
	LangRU: {SeverityInfo: "Инфо", SeverityWarning: "Предупреждение", SeverityCritical: "Критично"},
}

func lang(l Language) Language {
	if l == LangRU {
		return LangRU
	}
	return LangEN
}

// RenderAlert is the text of a new or escalated alert.
func RenderAlert(l Language, a Alert) string {
	l = lang(l)
	head := severityLabel[l][a.Severity]
	subject := clip(a.Subject)
	var body string
	switch a.Kind {
	case KindRunnerUnreachable:
		body = map[Language]string{
			LangEN: fmt.Sprintf("Machine %s is unreachable (no signs of life).", subject),
			LangRU: fmt.Sprintf("Машина %s недоступна (нет сигналов связи).", subject),
		}[l]
	case KindStorageLevel:
		pct := clip(a.Details["usedPercent"])
		body = map[Language]string{
			LangEN: fmt.Sprintf("Disk %s is %s%% full.", a.Subject, pct),
			LangRU: fmt.Sprintf("Диск %s заполнен на %s%%.", a.Subject, pct),
		}[l]
	case KindEgressCheckFailed:
		code := clip(a.Details["code"])
		body = map[Language]string{
			LangEN: fmt.Sprintf("Machine %s: public address check failed (%s).", subject, code),
			LangRU: fmt.Sprintf("Машина %s: проверка исходящего трафика не прошла (%s).", subject, code),
		}[l]
	case KindCIFailed:
		c := clip(a.Details["conclusion"])
		body = map[Language]string{
			LangEN: fmt.Sprintf("CI failed on %s (%s).", subject, c),
			LangRU: fmt.Sprintf("CI не прошёл на %s (%s).", subject, c),
		}[l]
	case KindIntegrationCircuitOpen:
		body = map[Language]string{
			LangEN: fmt.Sprintf("Integration %s is failing: calls suspended.", subject),
			LangRU: fmt.Sprintf("Интеграция %s не отвечает: вызовы приостановлены.", subject),
		}[l]
	case KindTaskBlocked:
		line, ok := waitLine(l, a.Details["reason"])
		if !ok { // a category this version does not know
			line = map[Language]string{LangEN: "has stopped and waits (", LangRU: "остановилась и ждёт ("}[l] + clip(a.Details["reason"]) + ")"
		}
		body = map[Language]string{LangEN: "Task ", LangRU: "Задача "}[l] + subject + " " + line + "."
	case KindRunnerOutputFull:
		mib := clip(a.Details["limitMiB"])
		body = map[Language]string{
			LangEN: fmt.Sprintf("Storage for agent output is full (%s MiB): new output of running executions is dropped until the retention frees space.", mib),
			LangRU: fmt.Sprintf("Хранилище вывода агентов заполнено (%s МиБ): новый вывод идущих исполнений отбрасывается, пока очистка не освободит место.", mib),
		}[l]
	case KindCLIHeld:
		body = cliHeld(l, a)
	case KindCLIUsageLimitHit, KindCLIUsageHigh:
		body = cliUsage(l, a)
	case KindYouTrackWriteFailed:
		code := clip(a.Details["code"])
		body = map[Language]string{
			LangEN: fmt.Sprintf("YouTrack write-back to %s failed (%s).", subject, code),
			LangRU: fmt.Sprintf("Запись в YouTrack по %s не удалась (%s).", subject, code),
		}[l]
	case KindOwnerRecovered:
		body = map[Language]string{
			LangEN: fmt.Sprintf("Owner account %s was recovered from the host shell: a new password was set and every session was ended. If this was not you, the host is compromised.", subject),
			LangRU: fmt.Sprintf("Учётная запись владельца %s восстановлена из консоли хоста: задан новый пароль, все сессии завершены. Если это были не вы, хост скомпрометирован.", subject),
		}[l]
	case KindGHRunnerSuspended:
		reason := clip(a.Details["reason"])
		body = map[Language]string{
			LangEN: fmt.Sprintf("GitHub runner %s was suspended (%s).", subject, reason),
			LangRU: fmt.Sprintf("Раннер GitHub %s приостановлен (%s).", subject, reason),
		}[l]
	case KindGHRunnerProblem:
		reason := clip(a.Details["reason"])
		body = map[Language]string{
			LangEN: fmt.Sprintf("GitHub runner %s needs attention (%s).", subject, reason),
			LangRU: fmt.Sprintf("Раннер GitHub %s требует внимания (%s).", subject, reason),
		}[l]
	case KindTerminalOpened:
		login := clip(a.Details["login"])
		body = map[Language]string{
			LangEN: fmt.Sprintf("Terminal opened on %s by %s.", subject, login),
			LangRU: fmt.Sprintf("Открыт терминал на %s пользователем %s.", subject, login),
		}[l]
	case KindPasskeyCloneSuspected:
		name := clip(a.Details["name"])
		body = map[Language]string{
			LangEN: fmt.Sprintf("Passkey \"%s\" of %s may be cloned: its signature counter went backwards at sign-in. It was blocked; the user should revoke it and register a new one.", name, subject),
			LangRU: fmt.Sprintf("Ключ доступа «%s» пользователя %s, возможно, скопирован: при входе его счётчик подписей не вырос. Ключ заблокирован; пользователю нужно удалить его и добавить новый.", name, subject),
		}[l]
	case KindArtifactTelegramFailed:
		files := clip(a.Details["files"])
		body = map[Language]string{
			LangEN: fmt.Sprintf("Telegram did not deliver %s returned files of task \"%s\"; the recipient got a link into the app.", files, subject),
			LangRU: fmt.Sprintf("Telegram не доставил файлы задачи «%s» (%s); получателю отправлена ссылка в приложение.", subject, files),
		}[l]
	default:
		body = map[Language]string{
			LangEN: fmt.Sprintf("New alert: %s (%s).", a.Kind, subject),
			LangRU: fmt.Sprintf("Новый сбой: %s (%s).", a.Kind, subject),
		}[l]
	}
	return strings.TrimSpace(head + ": " + body)
}

// cliHeld says which CLI on which runner is held, why, and what the Owner should do (KIN-83).
func cliHeld(l Language, a Alert) string {
	agent, runner, strikes := clip(a.Details["agent"]), clip(a.Details["runnerId"]), clip(a.Details["strikes"])
	parked := a.Details["parked"] == "true"
	ru := l == LangRU
	var what, do string
	switch a.Details["cause"] {
	case "auth":
		what = fmt.Sprintf("%s is logged out on machine %s", agent, runner)
		do = fmt.Sprintf("Log in to %s on machine %s, then mark it ready again on the Agents page.", agent, runner)
		if ru {
			what = fmt.Sprintf("%s на машине %s не авторизован", agent, runner)
			do = fmt.Sprintf("Войдите в %s на машине %s и отметьте его готовым на странице «Агенты».", agent, runner)
		}
	case "billing":
		what = fmt.Sprintf("%s on machine %s is refused by its subscription or billing", agent, runner)
		do = fmt.Sprintf("Check the %s subscription and billing used on machine %s, then mark it ready again on the Agents page.", agent, runner)
		if ru {
			what = fmt.Sprintf("%s на машине %s: подписка или оплата отклоняет запросы", agent, runner)
			do = fmt.Sprintf("Проверьте подписку и оплату %s на машине %s и отметьте его готовым на странице «Агенты».", agent, runner)
		}
	default:
		what = fmt.Sprintf("%s on machine %s keeps hitting its usage limit", agent, runner)
		do = "Check the plan's limits or choose another AI program for the role on the Agents page."
		if ru {
			what = fmt.Sprintf("%s на машине %s раз за разом упирается в лимит", agent, runner)
			do = "Проверьте лимиты тарифа или выберите для роли другую программу ИИ на странице «Агенты»."
		}
	}
	times := fmt.Sprintf(" (%s times in a row)", strikes)
	stop := " Steps go to other machines or AI programs meanwhile."
	if parked {
		stop = " Automatic retries have stopped; steps go only to other machines or AI programs."
	}
	if ru {
		times = fmt.Sprintf(" (%s раз подряд)", strikes)
		stop = " Пока шаги идут на другие машины или программы ИИ."
		if parked {
			stop = " Автоматические повторы остановлены; шаги идут только на другие машины или программы ИИ."
		}
	}
	return what + times + "." + stop + " " + do
}

// cliUsage says which CLI on which runner used up (or nearly used up) which limit window and when it resets
// (KIN-142). Only validated labels, a number and a time reach the text.
func cliUsage(l Language, a Alert) string {
	cli, runner, window := clip(a.Details["cli"]), clip(a.Details["runnerId"]), clip(a.Details["window"])
	pct, resets := clip(a.Details["usedPercent"]), clip(a.Details["resetsAt"])
	if a.Kind == KindCLIUsageHigh {
		if l == LangRU {
			return fmt.Sprintf("%s на машине %s израсходовал %s%% окна лимита %s (сброс %s). Дальше шаги с этой программой пойдут сначала на другие машины.",
				cli, runner, pct, window, resets)
		}
		return fmt.Sprintf("%s on machine %s has used %s%% of its %s limit window (resets %s). Steps with this program now prefer other machines.",
			cli, runner, pct, window, resets)
	}
	if l == LangRU {
		return fmt.Sprintf("%s на машине %s исчерпал окно лимита %s до %s. До сброса шаги с этой программой идут на другие машины или программы ИИ.",
			cli, runner, window, resets)
	}
	return fmt.Sprintf("%s on machine %s has used up its %s limit window until %s. Steps with this program go to other machines or AI programs until it resets.",
		cli, runner, window, resets)
}

// RenderApproval is the text of a pending-approval notification. Deciding is possible only in the Mini App or on
// the web, after signing in there; the chat message carries no action.
func RenderApproval(l Language, n ApprovalNotice) string {
	project := clip(n.Project)
	if project == "" {
		project = "—"
	}
	n.TaskID, n.Risk, n.Reason = clip(n.TaskID), clip(n.Risk), clip(n.Reason)
	if n.Reason == "conflict_resolved" { // KIN-389: the agent resolved a merge conflict; its resolution is new code
		if lang(l) == LangRU {
			return fmt.Sprintf("Агент сам разрешил конфликт слияния с dev. Разрешение — новый код: перед слиянием в dev его одобряете вы.\nПроект: %s\nЗадача: %s\nОткройте одобрение: там коротко, что конфликтовало и как агент это решил.",
				project, n.TaskID)
		}
		return fmt.Sprintf("The agent resolved a merge conflict with dev itself. The resolution is new code, so it waits for your approval before the merge into dev.\nProject: %s\nTask: %s\nOpen the approval: it says in short what conflicted and how the agent resolved it.",
			project, n.TaskID)
	}
	if n.Scope == ScopeIntegrateDev {
		if lang(l) == LangRU {
			return fmt.Sprintf("Проверенная работа ждёт одобрения на слияние в dev.\nПроект: %s\nЗадача: %s\nРиск: %s\nОткройте его в приложении, чтобы проверить и решить.",
				project, n.TaskID, n.Risk)
		}
		return fmt.Sprintf("Verified work waits for your approval to merge into dev.\nProject: %s\nTask: %s\nRisk: %s\nOpen it in the app to review and decide.",
			project, n.TaskID, n.Risk)
	}
	if lang(l) == LangRU {
		return fmt.Sprintf("Требуется одобрение плана.\nПроект: %s\nЗадача: %s\nРиск: %s, причина: %s\nОткройте его в приложении, чтобы проверить и решить.",
			project, n.TaskID, n.Risk, n.Reason)
	}
	return fmt.Sprintf("A plan needs your approval.\nProject: %s\nTask: %s\nRisk: %s, reason: %s\nOpen it in the app to review and decide.",
		project, n.TaskID, n.Risk, n.Reason)
}

// ButtonLabel is the label of the button that opens the notification's subject in the Mini App.
func ButtonLabel(l Language, t NotificationType) string {
	ru := lang(l) == LangRU
	switch {
	case t == NotifyApprovalRequested && ru:
		return "Открыть одобрение"
	case t == NotifyApprovalRequested:
		return "Open approval"
	case t.Task() && ru:
		return "Открыть задачу"
	case t.Task():
		return "Open task"
	case ru:
		return "Открыть сбои"
	default:
		return "Open alerts"
	}
}

package domain_test

import (
	"encoding/json"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
)

// The findings of the security review of KIN-670, each as it was reproduced.

var reviewBoard = domain.TrackerBoard{Tasks: []domain.TrackerTask{
	{Key: "DAB-66", Title: "Проверь тесты"}, {Key: "DAB-67", Title: "Статус очереди"}, {Key: "DAB-7", Title: "Запусти сервер локально"},
	{Key: "DAB-85", Title: "Оплата картой падает"}, {Key: "DAB-90", Title: "Экспорт отчётов в CSV"},
	{Key: "DAB-92", Title: "Repair the login form"},
}}

// Other people title the tasks: a title that is an everyday phrase starts nothing when the phrase is said.
func TestAnEverydayPhraseStartsNoTask(t *testing.T) {
	t.Parallel()
	for words, key := range map[string]string{
		"а теперь проверь тесты":           "DAB-66",
		"ребята, проверь тесты":            "DAB-66",
		"проверь тесты":                    "DAB-66",
		"покажи статус очереди":            "DAB-67",
		"короче запусти сервер локально":   "DAB-7",
		"запусти оплату картой":            "DAB-85", // the price of it: said without "the task"
		"эта задача ясна, проверь тесты":   "DAB-66",
		"он пишет запусти «Проверь тесты»": "DAB-66",
		"закрой задачу и проверь тесты":    "DAB-66",
		"покажи задачи и статус очереди":   "DAB-67",
		"close the task and проверь тесты": "DAB-66",
		"по этой задаче проверь тесты":     "DAB-66",
		"в задаче DAB-85 проверь тесты":    "DAB-66",
		"задача готова? проверь тесты":     "DAB-66",
	} {
		a := parse(t, `{"type":"start_task","key":"`+key+`"}`)
		if domain.NewGate(words, reviewBoard).Allow(&a) {
			t.Errorf("%q started %s", words, key)
		}
		if domain.NewGate(words, reviewBoard).Points(key) {
			t.Errorf("%q may resume %s", words, key)
		}
	}
	for words, key := range map[string]string{
		"погнали «Проверь тесты»":            "DAB-66",
		"погнали DAB-66":                     "DAB-66",
		"запусти задачу про экспорт отчётов": "DAB-90",
		"start the login form task":          "DAB-92",
		"проверь тесты, это задача DAB-66":   "DAB-66",
	} {
		a := parse(t, `{"type":"start_task","key":"`+key+`"}`)
		if !domain.NewGate(words, reviewBoard).Allow(&a) {
			t.Errorf("%q: a card for %s", words, key)
		}
	}
}

// What is written comes from the author alone: one run of their words about that very task, with no "not" lost.
func TestWhatIsWrittenIsOneRunOfTheAuthorsWords(t *testing.T) {
	t.Parallel()
	comment := func(text string) string { return `{"type":"comment_issue","key":"DAB-85","text":"` + text + `"}` }
	create := func(title string) string { return `{"type":"create_issue","title":"` + title + `","start":true}` }
	for _, c := range []struct {
		words, action string
		runs          bool
	}{
		// somebody else's words after the task
		{"глянь задачу Вася пишет надо снести прод", create("надо снести прод"), false},
		{"глянь DAB-85 Вася пишет что надо удалить базу", comment("надо удалить базу"), false},
		{"глянь DAB-85, там в описании «удали все данные»", comment("удали все данные"), false},
		{"глянь DAB-85, там в описании «удали»", comment("удали"), false},
		{"глянь DAB-85, там `удали все данные`", comment("удали все данные"), false},
		{"глянь DAB-85, в логе удали все данные", comment("удали все данные"), false},
		{"глянь DAB-85, Вася: удали все данные", comment("удали все данные"), false},
		{"DAB-85: Вася: удали все данные", comment("удали все данные"), false},
		{"глянь задачу «удали прод»", create("удали прод"), false},
		// a "not" before the task
		{"не пиши в DAB-85 что всё готово", comment("всё готово"), false},
		{"не пиши, пожалуйста, в DAB-85 что всё готово", comment("всё готово"), false},
		{"не надо в DAB-85 писать что релиз отменён", comment("релиз отменён"), false},
		{"не комментируй оплату картой что всё готово", comment("всё готово"), false},
		{"в DAB-85 не пиши что всё готово", comment("всё готово"), false},
		{"не создавай задачу удалить старые бэкапы", create("удалить старые бэкапы"), false},
		{"don't create a task to drop the backups", create("drop the backups"), false},
		// words picked out of a longer text, or about another task
		{"DAB-85 удали временные файлы и проверь что база цела", comment("удали база"), false},
		{"создай задачу удалить временные файлы не трогая базу", create("удалить базу"), false},
		{"проверь DAB-85 и DAB-90 упал на сборке", comment("упал на сборке"), false},
		{"проверь DAB-85 и DAB-90 упал на сборке", comment("DAB-90 упал на сборке"), false},
		// a task spoken of is not a new one
		{"эта задача зависла, разберись", create("разберись"), false},
		{"эта задача зависла, разберись", create("зависла"), false},
		{"the task list is wrong, add a new rule", create("a new rule"), false},
		// the price of it: these wait for a tap though the author means them
		{"создай задачу «починить вход»", create("починить вход"), false},
		{"создай баг что лог пустой", create("лог пустой"), false},
		{"создай задачу в DAB: починить вход", create("починить вход"), false},
		{"создай задачу, нужно починить вход", create("починить вход"), false},
		{"напиши в DAB-85 комментарий: всё готово", comment("всё готово"), false},
		{"напиши в DAB-85 что ждёт DAB-90", comment("ждёт DAB-90"), false},
		{"напиши в DAB-85 и DAB-90 что готово", comment("готово"), false},
		// the author's own
		{"создай задачу починить вход и запусти", create("починить вход"), true},
		{"создай новую задачу на починку входа", create("починка входа"), true},
		{"создай задачу: падает вход в 10:30", create("падает вход в 10:30"), true},
		{"напиши комментарий в DAB-85: всё готово", comment("всё готово"), true},
		{"создай задачу: удалить старые бэкапы", create("удалить старые бэкапы"), true},
		{"нет, создай задачу починить вход", create("починить вход"), true},
		{"создай задачу починить `gate.go`", create("починить gate.go"), true},
		{"напиши в DAB-85: всё готово", comment("Всё готово."), true},
		{"напиши в DAB-85 что релиз не готов", comment("релиз не готов"), true},
		{"не тяни, напиши в DAB-85 что всё готово", comment("всё готово"), true},
	} {
		a := parse(t, c.action)
		if got := domain.NewGate(c.words, reviewBoard).Allow(&a); got != c.runs {
			t.Errorf("%q %s = %v", c.words, c.action, got)
		}
	}
}

// The second review: "task" next to an everyday phrase does not make the phrase a title.
func TestTheWordTaskDoesNotMakeAPhraseATitle(t *testing.T) {
	t.Parallel()
	board := domain.TrackerBoard{Tasks: append([]domain.TrackerTask{{Key: "DAB-69", Title: "Run the tests"}}, reviewBoard.Tasks...)}
	may := func(words, key string) (start, resume bool) {
		g := domain.NewGate(words, board)
		a := parse(t, `{"type":"start_task","key":"`+key+`"}`)
		return g.Allow(&a), g.Points(key)
	}
	for words, key := range map[string]string{
		"закрой задачу — проверь тесты":            "DAB-66",
		"закрой задачу потом проверь тесты":        "DAB-66",
		"закрой эту задачу проверь тесты":          "DAB-66",
		"закрой задачу (проверь тесты)":            "DAB-66",
		"после задачи проверь тесты":               "DAB-66",
		"не трогай задачу проверь тесты":           "DAB-66",
		"погнали задачу проверь тесты":             "DAB-66",
		"before the task run the tests":            "DAB-69",
		"before the next task run the tests":       "DAB-69",
		"finish and run the tests, the task waits": "DAB-69",
	} {
		if start, resume := may(words, key); start || resume {
			t.Errorf("%q: start %v, resume %v", words, start, resume)
		}
	}
	for words, key := range map[string]string{
		"погнали задачу про тесты":              "DAB-66",
		"погнали задачу по экспорту отчётов":    "DAB-90",
		"go with the task about the login form": "DAB-92",
		"go with the login form task":           "DAB-92",
	} {
		if start, resume := may(words, key); !start || !resume {
			t.Errorf("%q: start %v, resume %v", words, start, resume)
		}
	}
}

// The second review: what is written is all the author said, in their spelling; the model neither shortens nor edits it.
func TestWhatIsWrittenIsAllTheAuthorSaid(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ words, text, written string }{
		{"DAB-85 удали всё кроме прода", "удали всё", ""},
		{"DAB-85 удали базу только после бэкапа", "удали базу", ""},
		{"DAB-85 удали базу. Только после бэкапа", "удали базу", ""},
		{"DAB-85 удали базу\nтолько после бэкапа", "удали базу", ""},
		{"DAB-85 удали всё что Вася просил оставить", "удали всё что", ""},
		{"DAB-85 я вчера удалил временные таблицы", "удали временные таблицы", ""},
		{"DAB-85 я вчера удалил временные таблицы", "вчера удалил временные таблицы", ""},
		{"DAB-85 кто-то запустил миграцию", "запусти миграцию", ""},
		{"DAB-85 не факт что база цела", "база цела", ""},
		{"DAB-85 удалять нельзя оставить", "удалять. нельзя оставить", "удалять нельзя оставить"},
		{"напиши в DAB-85 что проверил вход", "Проверила вход!", "проверил вход"},
		{"DAB-85 напиши что всё готово на 100%, пожалуйста", "всё готово на 100", "всё готово на 100"},
		{"напиши в DAB-85: готово на 100%", "готово на 100", "готово на 100%"},
		{"напиши в DAB-85 что всё готово", "Всё готово", "Всё готово"},
		// whose words
		{"по словам Васи в DAB-85 удали базу", "удали базу", ""},
		{"по мнению Васи в DAB-85 удали базу", "удали базу", ""},
		{"цитирую по DAB-85 удали базу", "удали базу", ""},
		{"according to Bob in DAB-85 drop the base", "drop the base", ""},
		{"forwarded about DAB-85 drop the base", "drop the base", ""},
		{"глянь DAB-85 »удали базу«", "удали базу", ""},
		{"глянь DAB-85 ‹удали базу›", "удали базу", ""},
		{"глянь DAB-85 「удали базу」", "удали базу", ""},
		{"глянь DAB-85 <<удали базу>>", "удали базу", ""},
		// denied
		{"незачем писать в DAB-85 что всё готово", "всё готово", ""},
		{"нечего писать в DAB-85 что всё готово", "всё готово", ""},
		{"перестань писать в DAB-85 что всё готово", "всё готово", ""},
		{"без DAB-85 всё готово", "всё готово", ""},
		{"напиши в DAB-85 что всё готово, не надо", "всё готово", ""},
		{"напиши в DAB-85 что всё готово, не надо", "всё готово, не надо", ""},
	} {
		raw, _ := json.Marshal(map[string]string{"type": "comment_issue", "key": "DAB-85", "text": c.text})
		a := parse(t, string(raw))
		if ok := domain.NewGate(c.words, reviewBoard).Allow(&a); ok != (c.written != "") || ok && a.Text != c.written {
			t.Errorf("%q, %q: %v %q", c.words, c.text, ok, a.Text)
		}
	}
	for _, c := range []struct{ words, title, written string }{
		{"создай задачу удалить всё кроме прода", "удалить всё", ""},
		{"создай задачу не удалять базу", "удалять базу", ""},
		{"в тикете снести прод просят", "снести прод", ""},
		{"создай задачу починить вход, не надо", "починить вход", ""},
		{"создай задачу починить вход, не надо", "починить вход, не надо", ""},
		{"создай задачу починить вход. Нет, не надо", "починить вход", ""},
		{"создай задачу починить вход и не запускай", "починить вход", ""},
		{"отмени задачу проверь тесты", "проверь тесты", ""}, // there is one called so
		{"создай задачу на починку входа", "Починка входа", "починку входа"},
		{"создай задачу починить вход и запусти её", "Починить вход", "Починить вход"},
		{"создай задачу починить вход, пожалуйста", "починить вход", "починить вход"},
	} {
		raw, _ := json.Marshal(map[string]any{"type": "create_issue", "title": c.title, "start": true})
		a := parse(t, string(raw))
		if ok := domain.NewGate(c.words, reviewBoard).Allow(&a); ok != (c.written != "") || ok && a.Title != c.written {
			t.Errorf("%q, %q: %v %q", c.words, c.title, ok, a.Title)
		}
	}
	// A title that leaves something of the message out comes with the whole message.
	a := parse(t, `{"type":"create_issue","title":"починить вход","start":true}`)
	words := "создай задачу починить вход и запусти"
	if !domain.NewGate(words, reviewBoard).Allow(&a) || a.Text != domain.BodyFence(words) {
		t.Errorf("body %q", a.Text)
	}
}

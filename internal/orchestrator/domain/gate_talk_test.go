package domain_test

import (
	"testing"

	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
)

// KIN-665: the way the owner actually talks needs no card.
func TestSpokenRequestsNeedNoCard(t *testing.T) {
	t.Parallel()
	start := func(k string) string { return `{"type":"start_task","key":"` + k + `"}` }
	move := func(k, s string) string { return `{"type":"set_stage","key":"` + k + `","stage":"` + s + `"}` }
	comment := func(k string) string { return `{"type":"comment_issue","key":"` + k + `","text":"проверил"}` }
	for words, action := range map[string]string{
		"ну что, поехали, запусти DAB-85":           start("DAB-85"),
		"ну что поехали запусти DAB-85":             start("DAB-85"),
		"короче запусти DAB-85":                     start("DAB-85"),
		"запусти DAB-85 ещё раз":                    start("DAB-85"),
		"запусти DAB-85 сегодня":                    start("DAB-85"),
		"перезапусти DAB-85":                        start("DAB-85"),
		"закинь DAB-85 в ревью":                     move("DAB-85", "Review"),
		"кинь DAB-85 в бэклог":                      move("DAB-85", "Backlog"),
		"напиши в комменты DAB-85 что всё проверил": comment("DAB-85"),
		"оставь комментарий в DAB-85: проверил":     comment("DAB-85"),
		"добавь комментарий в DAB-85 проверил":      comment("DAB-85"),
		"черкани в DAB-85 что проверил":             comment("DAB-85"),
		"отпиши в даб 85 что проверил":              comment("DAB-85"),
		"врубай DAB-85":                             start("DAB-85"),
		"вруби даб 85 щас":                          start("DAB-85"),
		"стартани DAB-85 плиз":                      start("DAB-85"),
		"го запусти DAB-85":                         start("DAB-85"),
		"запусти DAB-85 сейчас же":                  start("DAB-85"),
		"давай уже запускай DAB-85":                 start("DAB-85"),
		"блин ну запусти DAB-85 уже":                start("DAB-85"),
		"значит так, запусти DAB-85":                start("DAB-85"),
		"вот теперь запусти DAB-85 заново":          start("DAB-85"),
		"будь добр запусти DAB-85":                  start("DAB-85"),
		"погнали, запусти DAB-85":                   start("DAB-85"),
		"двинь DAB-85 в ревью":                      move("DAB-85", "Review"),
		"переведи DAB-85 в ревью по-быстрому":       move("DAB-85", "Review"),
		"запусти даб восемьдесят пять":              start("DAB-85"),
		"запусти кин двенадцать":                    start("KIN-12"),
		"перенеси даб девяносто в ревью":            move("DAB-90", "Review"),
		"restart DAB-85":                        start("DAB-85"),
		"hey just run DAB-85 again":             start("DAB-85"),
		"стоп, запусти DAB-85":                  start("DAB-85"),
		"нет, запусти DAB-85":                   start("DAB-85"),
		"запусти DAB-90, отбой, запусти DAB-85": start("DAB-85"),
	} {
		g := domain.NewGate(words, talkBoard)
		a := parse(t, action)
		if !g.Allow(&a) {
			t.Errorf("%q: a card for %s", words, action)
		}
	}
}

// KIN-665: wider vocabulary opens none of these.
func TestWiderWordsStillAskForNothing(t *testing.T) {
	t.Parallel()
	board := talkBoard
	board.Tasks = append(append([]domain.TrackerTask(nil), talkBoard.Tasks...),
		domain.TrackerTask{Key: "DAB-7", Title: "Запусти сервер локально", Stage: "Backlog"})
	for words, action := range map[string]string{
		"запусти сервер локально":          `{"type":"start_task","key":"DAB-7"}`,
		"запусти DAB-85, отбой":            `{"type":"start_task","key":"DAB-85"}`,
		"запусти DAB-85, шутка":            `{"type":"start_task","key":"DAB-85"}`,
		"запусти DAB-85, это шутка":        `{"type":"start_task","key":"DAB-85"}`,
		"запусти DAB-85, нет, стой":        `{"type":"start_task","key":"DAB-85"}`,
		"запусти DAB-85, cancel that":      `{"type":"start_task","key":"DAB-85"}`,
		"запусти DAB-85 cancel that":       `{"type":"start_task","key":"DAB-85"}`,
		"запусти DAB-85. Отставить":        `{"type":"start_task","key":"DAB-85"}`,
		"напиши DAB-85":                    `{"type":"comment_issue","key":"DAB-85","text":"напиши"}`,
		"напиши в DAB-85":                  `{"type":"comment_issue","key":"DAB-85","text":"напиши"}`,
		"оставь DAB-85 в покое":            `{"type":"set_stage","key":"DAB-85","stage":"Review"}`,
		"ну что там DAB-85":                `{"type":"start_task","key":"DAB-85"}`,
		"запусти DAB-85 сегодня вечером":   `{"type":"start_task","key":"DAB-85"}`,
		"запусти даб восемь пять":          `{"type":"start_task","key":"DAB-8"}`,
		"запусти даб восемьдесят, пять":    `{"type":"start_task","key":"DAB-85"}`,
		"запусти даб восемьдесят пять раз": `{"type":"start_task","key":"DAB-85"}`,
		"запусти DAB-85 потом":             `{"type":"start_task","key":"DAB-85"}`,
		"запусти DAB-85, стоп":             `{"type":"start_task","key":"DAB-85"}`,
		"сегодня не запускай DAB-85":       `{"type":"start_task","key":"DAB-85"}`,
		"короче он сказал запусти DAB-85":  `{"type":"start_task","key":"DAB-85"}`,
		"вот лог запусти DAB-85":           `{"type":"start_task","key":"DAB-85"}`,
		"значит если что запусти DAB-85":   `{"type":"start_task","key":"DAB-85"}`,
		"запусти даб один из тестов":       `{"type":"start_task","key":"DAB-1"}`,
		"он кинул DAB-85 в ревью":          `{"type":"set_stage","key":"DAB-85","stage":"Review"}`,
		"Вася: кинь DAB-85 в ревью":        `{"type":"set_stage","key":"DAB-85","stage":"Review"}`,
		"кинь мне DAB-85":                  `{"type":"set_stage","key":"DAB-85","stage":"Review"}`,
		"оставь DAB-85 в ревью":            `{"type":"set_stage","key":"DAB-85","stage":"Review"}`,
	} {
		g := domain.NewGate(words, board)
		a := parse(t, action)
		if g.Allow(&a) {
			t.Errorf("%q ran %s", words, action)
		}
	}
}

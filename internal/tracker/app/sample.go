package app

import (
	"context"
	"fmt"

	projects "github.com/tr1gl1de/kindevai/internal/projects/domain"
	"github.com/tr1gl1de/kindevai/internal/tracker/domain"
)

// The setup guide's first task (KIN-282): a card with a fixed, harmless text, started at once. Its plan touches only
// the README, which the risk policy would start and merge into the integration branch by itself, so the task is held
// for the Owner in the transaction that creates it: nothing can run or merge before the hold is there.

// sampleCard is the card's text. It names what must not happen, but the guarantee is the hold, not the text.
var sampleCard = map[string]domain.IssueInput{
	"en": {
		Title: "Add a short project overview to the README",
		Description: "Read the repository and add a section \"Project overview\" to README.md: three to five sentences about what " +
			"the project does and where its main parts are.\n\n" +
			"- If there is no README.md, create it with this section only.\n" +
			"- If the README already has such a section, improve its wording a little.\n" +
			"- Change no other file. Install nothing and add no dependencies.",
	},
	"ru": {
		Title: "Добавить в README короткий обзор проекта",
		Description: "Прочитайте репозиторий и добавьте в README.md раздел «Обзор проекта»: три–пять предложений о том, что делает " +
			"проект и где находятся его основные части.\n\n" +
			"- Если README.md нет, создайте его только с этим разделом.\n" +
			"- Если такой раздел уже есть, немного улучшите его текст.\n" +
			"- Другие файлы не меняйте. Ничего не устанавливайте и не добавляйте зависимостей.",
	},
}

// Samples starts the setup guide's first task.
type Samples struct {
	Cards interface {
		CreateIssue(ctx context.Context, a projects.Actor, in CreateIssue) (IssueDetails, error)
	}
	Runs interface {
		Run(ctx context.Context, actor projects.Actor, key string, force bool, seen string) (RunResult, error)
	}
	// Hold makes the task ask the Owner before it starts and before it merges.
	Hold func(ctx context.Context, a projects.Actor, taskID string) error
	Tx   interface {
		InTx(ctx context.Context, fn func(ctx context.Context) error) error
	}
}

// Start creates the card in the project, starts the agent and holds the task, all or nothing. An unknown language
// gets the English text.
func (s *Samples) Start(ctx context.Context, actor projects.Actor, projectID, language string) (RunResult, error) {
	in, ok := sampleCard[language]
	if !ok {
		in = sampleCard["en"]
	}
	in.Assignee = domain.AssigneeAgent
	var out RunResult
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		card, err := s.Cards.CreateIssue(ctx, actor, CreateIssue{ProjectID: projectID, Input: in})
		if err != nil {
			return fmt.Errorf("sample card: %w", err)
		}
		if out, err = s.Runs.Run(ctx, actor, card.Key, false, ""); err != nil {
			return fmt.Errorf("sample card %s: %w", card.Key, err)
		}
		if err := s.Hold(ctx, actor, out.TaskID); err != nil {
			return fmt.Errorf("holding the sample task: %w", err)
		}
		return nil
	})
	if err != nil {
		return RunResult{}, err
	}
	return out, nil
}

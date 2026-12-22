import { useTranslation } from "react-i18next";
import { Button } from "../../ui/Button";
import type { ChatDraft } from "./useDraft";
import "./request.css";

/**
 * What a person should know about the words in a chat field (KIN-580), one quiet line over it: they came back, another tab has
 * others, or they are not kept. `files`: the field takes files, which a draft does not promise. `onDiscard` gets the focus
 * back to the field, as the button goes away with the words.
 */
export function DraftNotice({ draft, files, onDiscard }: { draft: ChatDraft; files?: boolean; onDiscard?: () => void }) {
  const { t } = useTranslation();
  const line = (words: string, action?: string, run?: () => void) => (
    <p className="row draft-notice small">
      {words}
      {action && (
        <Button size="sm" variant="ghost" onClick={run}>
          {action}
        </Button>
      )}
    </p>
  );
  return (
    <div aria-live="polite" className="draft-notices">
      {draft.restored && line(t(files ? "request.draftRestoredFiles" : "request.restored"), t("request.draftDiscard"), () => {
        draft.discard();
        onDiscard?.();
      })}
      {draft.other !== undefined && line(t("request.draftOther"), t("request.draftTake"), draft.takeOther)}
      {draft.secret && line(t("request.draftSecret"))}
    </div>
  );
}

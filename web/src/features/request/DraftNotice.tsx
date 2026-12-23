import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "../../ui/Button";
import type { ChatDraft } from "./useDraft";
import "./request.css";

/**
 * What a person should know about the words in a chat field (KIN-580), one quiet line over it: they came back, or they are
 * not kept. `files`: the field takes files, which a draft does not promise. `onDiscard` gets the focus
 * back to the field, as the button goes away with the words.
 */
export function DraftNotice({ draft, files, onDiscard }: {
  draft: Pick<ChatDraft, "restored" | "secret" | "tooLong" | "unsaved" | "discard">;
  files?: boolean;
  onDiscard?: () => void;
}) {
  const { t } = useTranslation();
  // The words are there from the first render; the line comes after it, into a region a screen reader already watches.
  const [watched, setWatched] = useState(false);
  // oxlint-disable-next-line react/set-state-in-effect -- the point: the second render is what gets announced
  useEffect(() => setWatched(true), []);
  const line = (words: string, action?: { text: string; label?: string; run: () => void }) => (
    <p className="row draft-notice small">
      {words}
      {action && (
        <Button size="sm" variant="ghost" aria-label={action.label} onClick={action.run}>
          {action.text}
        </Button>
      )}
    </p>
  );
  return (
    <div aria-live="polite" className="draft-notices">
      {watched && draft.restored && line(t(files ? "request.draftRestoredText" : "request.draftRestored"), {
        text: t("request.draftDelete"),
        label: t("request.draftDeleteLabel"),
        run: () => {
          draft.discard();
          onDiscard?.();
        },
      })}
      {draft.secret && line(t("request.draftSecret"))}
      {!draft.secret && draft.tooLong && line(t("request.draftTooLong"))}
      {!draft.secret && !draft.tooLong && draft.unsaved && line(t("request.draftNotStored"))}
    </div>
  );
}

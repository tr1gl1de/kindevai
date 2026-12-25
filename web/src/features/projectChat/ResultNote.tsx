import { useTranslation } from "react-i18next";
import { Disclosure } from "../../ui/Disclosure";

// KIN-657: the platform reports a refusal in short English (cmd/ai-platform orchestrator_tracker.go). The known lines are
// said in the reader's language; anything else stays, as it came, in the folded technical details.
const KNOWN = {
  "stage: closes_task": "projectChat.actions.result_closes_task",
  "stage: state_unknown": "projectChat.actions.result_state_unknown",
  "title: title_format": "projectChat.actions.result_title",
  "description: description_too_long": "projectChat.actions.result_description",
  "description: description_format": "projectChat.actions.result_description",
  "the tracker has not confirmed it yet": "projectChat.actions.result_unconfirmed",
  "the agent works on this task already": "projectChat.actions.result_working",
  "the task waits for a project admin to plan it": "projectChat.actions.result_waits_admin",
} as const;
const PREFIXES = [
  ["blocked by ", "projectChat.actions.result_blocked"],
  ["skipped (not queued): ", "projectChat.actions.result_skipped"],
] as const;
/** The tracker's own word follows these: the sentence says it was refused, the rest is folded. */
const REFUSED = "the tracker refused it:";

/** Whether the line says by itself what went wrong: then the card needs no general "it failed, try again". */
export const isKnownResult = (result: string | undefined) =>
  !!result && (Object.hasOwn(KNOWN, result) || PREFIXES.some(([p]) => result.startsWith(p)));

export function ResultNote({ result }: { result: string }) {
  const { t } = useTranslation();
  const known = Object.hasOwn(KNOWN, result) ? KNOWN[result as keyof typeof KNOWN] : undefined;
  const prefixed = PREFIXES.find(([p]) => result.startsWith(p));
  const words = known ? t(known)
    : prefixed ? t(prefixed[1], { keys: result.slice(prefixed[0].length, prefixed[0].length + 200) })
    : t(result.startsWith(REFUSED) ? "projectChat.actions.result_refused" : "projectChat.actions.result_other");
  return (
    <>
      <p className="chat-plain-text muted small" role="note">{words}</p>
      {!known && !prefixed && (
        <Disclosure title={t("projectChat.actions.technical")} variant="technical"><p className="chat-plain-text small">{result}</p></Disclosure>
      )}
    </>
  );
}

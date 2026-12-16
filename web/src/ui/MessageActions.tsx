import { useTranslation } from "react-i18next";
import { Button } from "./Button";
import { CopyButton } from "./CopyButton";
import { Icon } from "./Icon";
import { editIcon, retryIcon } from "./icons";

/**
 * What can be done with one chat message (KIN-429): copy it; for the person's last question, edit it and send it again
 * (`onEdit`: the screen puts it back into the composer); for the agent's last answer, ask again (`onRetry`). Quiet
 * buttons with their words (ux.md: a word beside the icon), small on a wide screen with a mouse, 44 px on touch.
 * `describedBy`: the id of the message, so the buttons of several messages tell apart (KIN-187).
 */
export function MessageActions({ text, onEdit, onRetry, describedBy }: {
  text: string;
  onEdit?: () => void;
  onRetry?: () => void;
  describedBy?: string;
}) {
  const { t } = useTranslation();
  return (
    // oxlint-disable-next-line jsx-a11y/prefer-tag-over-role -- buttons of one message, not form fields: a named group (APG), not a <fieldset>
    <div role="group" aria-label={t("chat.actions")} className="row-actions message-actions">
      <CopyButton text={text} size="sm" variant="ghost" label={t("chat.copyMessage")} failedHint={t("chat.copyFailed")} describedBy={describedBy} />
      {onEdit && (
        <Button size="sm" variant="ghost" icon={<Icon of={editIcon} />} aria-describedby={describedBy} onClick={onEdit}>
          {t("chat.edit")}
        </Button>
      )}
      {onRetry && (
        <Button size="sm" variant="ghost" icon={<Icon of={retryIcon} />} aria-describedby={describedBy} onClick={onRetry}>
          {t("chat.retry")}
        </Button>
      )}
    </div>
  );
}

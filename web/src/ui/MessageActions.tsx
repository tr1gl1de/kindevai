import { useTranslation } from "react-i18next";
import { IconButton } from "./Button";
import { useCopy } from "./CopyButton";
import { Icon, type IconNode } from "./Icon";
import { copyIcon, editIcon, retryIcon } from "./icons";
import { Tooltip } from "./Tooltip";

/**
 * What can be done with one chat message (KIN-429): copy it; for the person's last question, edit it and send it again
 * (`onEdit`: the screen puts it back into the composer); for the agent's last answer, ask again (`onRetry`). Icon buttons
 * with a name and a hint, as in every chat (KIN-435): in words they weighed more than the message. With a mouse they show
 * on the message under the pointer or with the focus (chat.css); a finger always sees them, 44 px each.
 * `describedBy`: the id of the message, so the buttons of several messages tell apart (KIN-187).
 */
export function MessageActions({ text, onEdit, onRetry, describedBy }: {
  text: string;
  onEdit?: () => void;
  onRetry?: () => void;
  describedBy?: string;
}) {
  const { t } = useTranslation();
  const { done, copy } = useCopy(text, t("chat.copyFailed"));
  const action = (label: string, icon: IconNode, onClick: () => void, ticked?: boolean) => (
    <Tooltip text={label}>
      <IconButton label={label} title={undefined} size="sm" icon={<Icon of={icon} />} done={ticked} aria-describedby={describedBy} onClick={onClick} />
    </Tooltip>
  );
  return (
    // oxlint-disable-next-line jsx-a11y/prefer-tag-over-role -- buttons of one message, not form fields: a named group (APG), not a <fieldset>
    <div role="group" aria-label={t("chat.actions")} className="row-actions message-actions">
      {action(t("chat.copyMessage"), copyIcon, copy, done)}
      {onEdit && action(t("chat.edit"), editIcon, onEdit)}
      {onRetry && action(t("chat.retry"), retryIcon, onRetry)}
    </div>
  );
}

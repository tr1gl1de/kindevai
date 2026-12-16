import { useTranslation } from "react-i18next";
import type { StepUpChallenge } from "../../api/client";
import { useNotify } from "../../ui/notify";
import { StepUpDialog } from "./StepUpDialog";

interface Props {
  challenge: StepUpChallenge;
  onGranted: () => void;
  onCancel: () => void;
}

/** The scope's action ("runner_revoke:r1" → "runner_revoke"). */
export const scopeAction = (scope: string) => scope.split(":", 1)[0] ?? "";

/**
 * KIN-442: the step-up prompt the shell opens for any 403 step_up_required (app/StepUpHost). It names the action from
 * the scope and offers the methods of the answer: a passkey first, then the password, then Telegram. Its own chunk,
 * so the first visit does not carry it. Cancel says, calmly, that nothing was changed.
 */
export function StepUpPrompt({ challenge, onGranted, onCancel }: Props) {
  const { t } = useTranslation();
  const notify = useNotify();
  const action = t(`stepUp.actions.${scopeAction(challenge.scope)}`, { defaultValue: t("stepUp.actions.default") });
  return (
    <StepUpDialog
      scope={challenge.scope}
      action={action}
      methods={challenge.methods}
      tier={challenge.tier}
      onGranted={onGranted}
      onCancel={() => {
        notify(t("stepUp.cancelled")); // not an error: the request was not sent again and nothing changed
        onCancel();
      }}
    />
  );
}

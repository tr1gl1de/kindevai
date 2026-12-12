import { useTranslation } from "react-i18next";
import { buttonClass } from "./Button";
import { useNotify } from "./notify";

/** Copies text to the clipboard and confirms via the status region; explains the fallback when unavailable. */
export function CopyButton({
  text,
  label,
  failedHint,
  describedBy,
  variant,
}: {
  text: string;
  label?: string;
  failedHint: string;
  /** The id of what is copied, so several Copy buttons on one screen tell apart (KIN-187). */
  describedBy?: string;
  /** "primary" when copying is the one main action of the view (KIN-266). */
  variant?: "primary";
}) {
  const { t } = useTranslation();
  const notify = useNotify();
  return (
    <button
      type="button"
      className={buttonClass(variant)}
      aria-describedby={describedBy}
      onClick={() => {
        const clip = typeof navigator !== "undefined" ? navigator.clipboard : undefined;
        if (!clip) {
          notify(failedHint);
          return;
        }
        clip.writeText(text).then(
          () => notify(t("users.copied")),
          () => notify(failedHint),
        );
      }}
    >
      {label ?? t("users.copy")}
    </button>
  );
}

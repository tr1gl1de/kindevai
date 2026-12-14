import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "./Button";
import { Icon } from "./Icon";
import { useNotify } from "./notify";

/** How long the tick stays on the button. */
const DONE_MS = 1_500;

/** Copies text to the clipboard and confirms on the button and via the status region; explains the fallback when unavailable. */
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
  const [done, setDone] = useState(false);
  useEffect(() => {
    if (!done) return;
    const timer = window.setTimeout(() => setDone(false), DONE_MS);
    return () => window.clearTimeout(timer);
  }, [done]);
  return (
    <Button
      variant={variant}
      aria-describedby={describedBy}
      done={done}
      icon={
        <Icon>
          <path d="M9 9h10v11H9zM15 9V4H5v11h4" />
        </Icon>
      }
      onClick={() => {
        const clip = typeof navigator !== "undefined" ? navigator.clipboard : undefined;
        if (!clip) {
          notify(failedHint);
          return;
        }
        clip.writeText(text).then(
          () => {
            setDone(true);
            notify(t("users.copied"));
          },
          () => notify(failedHint),
        );
      }}
    >
      {label ?? t("users.copy")}
    </Button>
  );
}

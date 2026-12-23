import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Button, type ButtonSize, type ButtonVariant } from "./Button";
import { Icon } from "./Icon";
import { copyIcon } from "./icons";
import { useNotify } from "./notify";

/** How long the tick stays on the button. */
const DONE_MS = 1_500;

/** Copies `text` and says so; `done` for a moment after it, for a tick on the button. */
export function useCopy(text: string, failedHint: string) {
  const { t } = useTranslation();
  const notify = useNotify();
  const [done, setDone] = useState(false);
  useEffect(() => {
    if (!done) return;
    const timer = window.setTimeout(() => setDone(false), DONE_MS);
    return () => window.clearTimeout(timer);
  }, [done]);
  const copy = () => {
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
  };
  return { done, copy };
}

/** Copies text to the clipboard and confirms on the button and via the status region; explains the fallback when unavailable. */
export function CopyButton({
  text,
  label,
  failedHint,
  describedBy,
  variant,
  size,
}: {
  text: string;
  label?: string;
  failedHint: string;
  /** The id of what is copied, so several Copy buttons on one screen tell apart (KIN-187). */
  describedBy?: string;
  /** "primary" when copying is the one main action of the view (KIN-266); "ghost" among a message's quiet actions. */
  variant?: Extract<ButtonVariant, "primary" | "ghost">;
  /** "sm" in a dense row: a code block's head, the actions under a chat message (KIN-429). */
  size?: ButtonSize;
}) {
  const { t } = useTranslation();
  const { done, copy } = useCopy(text, failedHint);
  return (
    <Button
      variant={variant}
      size={size}
      aria-describedby={describedBy}
      done={done}
      icon={<Icon of={copyIcon} />}
      onClick={copy}
    >
      {label ?? t("users.copy")}
    </Button>
  );
}

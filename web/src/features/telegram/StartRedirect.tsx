import { useEffect } from "react";
import { useNavigate } from "react-router";
import { fileHash, taskChatHash, type StartKind } from "./webapp";

// Loaded only when the Mini App was opened by a link (KIN-249: not part of the first visit's JS).

/** The page a notification's deep link opens after sign-in; null for the pre-sign-in flows. */
export function startPath(target: { kind: StartKind; token: string }): string | null {
  switch (target.kind) {
    case "approval":
      return `/approvals/${target.token}`;
    case "alert":
      return "/alerts";
    case "task":
      return `/tasks/${target.token}${taskChatHash}`; // task page (KIN-25) with its plan chat in view (KIN-145)
    case "work": // KIN-575: news of the task that is not an answer in its chat
      return `/tasks/${target.token}`;
    case "chat": // KIN-575: the project chat
      return `/projects/${target.token}/chat`;
    case "tasks":
      return "/tasks"; // the digest of folded task updates (KIN-144)
    case "artifact": {
      // KIN-134: a file too large for Telegram: its task page opens that file's preview (with its download).
      const m = /^([A-Za-z0-9-]+)_([A-Za-z0-9-]+)$/.exec(target.token);
      return m ? `/tasks/${m[1]}${fileHash(m[2]!)}` : null;
    }
    case "issue": // KIN-249: a card, from the notification of its blocker
      return /^[A-Za-z][A-Za-z0-9]{1,9}-\d{1,9}$/.test(target.token) ? `/issues/${target.token}` : null;
    case "board":
      return `/projects/${target.token}/board`;
    case "blockers": // everything that waits, or one project's
      return target.token === "all" ? "/blockers" : `/blockers?projectId=${target.token}`;
    default:
      return null;
  }
}

/**
 * A notification's Mini App link (startapp=approval_<id> / alert_<id> / task_<id> / issue_<KEY-n>) opens its page once,
 * after the Mini App sign-in: deciding an approval always happens there, with the signed-in session, never from the
 * chat. The page is marked as the first one, so Telegram's Back button leads to its parent page.
 */
export function StartRedirect({ target, onDone }: { target: { kind: StartKind; token: string }; onDone: () => void }) {
  const navigate = useNavigate();
  const to = startPath(target);
  useEffect(() => {
    if (to) void navigate(to, { replace: true, state: { tgFirst: true } });
    onDone();
  }, [to, navigate, onDone]);
  return null;
}

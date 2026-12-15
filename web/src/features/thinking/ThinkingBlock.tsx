import type { TFunction } from "i18next";
import { useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "../../ui/Button";
import { Icon } from "../../ui/Icon";
import { closedIcon, openIcon } from "../../ui/icons";
import { agentLabel } from "../../ui/labels";
import { useOpenChoice } from "./openChoice";
import { useThinking, type Thinking, type ThinkingOf } from "./useThinking";
import "./thinking.css";

/** Only the AI CLIs think: not the mock agent, nor the one that pushes a branch. */
const thinks = (agent: string | undefined) => agent === "claude" || agent === "codex";

/**
 * KIN-371: what the agent of an attempt thinks, while it runs. Stands anywhere: it fits its container, not the page.
 * After the end one line says that nothing was kept.
 */
export function AttemptThinking({ live, agent, ...of }: ThinkingOf & { live: boolean; agent?: string }) {
  const { t } = useTranslation();
  if (!thinks(agent)) return null;
  if (!live) return <p className="muted small">{t("thinking.ended")}</p>;
  return <LiveThinking key={`${of.stepId}/${of.fence}`} of={of} agent={agent!} />;
}

function LiveThinking({ of, agent }: { of: ThinkingOf; agent: string }) {
  const { t } = useTranslation();
  const [open, choose] = useOpenChoice();
  const thinking = useThinking(of, open);
  if (thinking.state === "off") return null;
  if (thinking.state === "ended") return <p className="muted small">{t("thinking.ended")}</p>;
  return <ThinkingBlock thinking={thinking} agent={agent} open={open} onOpen={choose} />;
}

/**
 * The view alone. It stands in regions that announce changes (the activity), so it opts out: thoughts arrive every other
 * second, and a screen reader's user reads them at their own pace (WCAG 4.1.3 asks to announce results, not a stream).
 */
export function ThinkingBlock({ thinking, agent, open, onOpen }: {
  thinking: Thinking;
  agent: string;
  open: boolean;
  onOpen: (open: boolean) => void;
}) {
  const { t } = useTranslation();
  return (
    <div className="thinking" aria-live="off">
      <details open={open} onToggle={(e) => e.currentTarget.open !== open && onOpen(e.currentTarget.open)}>
        <summary>
          <Icon of={open ? openIcon : closedIcon} size={16} />
          {t("thinking.title")}
          {thinking.active && <span className="thinking-now muted small">{t("thinking.now")}</span>}
        </summary>
        {open && (
          <>
            {thinking.text ? <Stream text={thinking.text} cut={thinking.cut} /> : <p className="muted small">{why(t, thinking, agent)}</p>}
            {thinking.failed && <p className="muted small">{t("thinking.failed")}</p>}
            <p className="muted small">{t("thinking.notKept")}</p>
          </>
        )}
      </details>
    </div>
  );
}

function why(t: TFunction, { state }: Thinking, agent: string): string {
  if (state === "hidden") return t("thinking.hidden", { agent: agentLabel(t, agent) });
  if (state === "none") return t("thinking.none");
  return t(state === "waiting" ? "thinking.waiting" : "thinking.loading"); // "text": known from the peek, not read yet
}

/** The CLIs begin a thought with a line "**Title**": the only markup that is read, and it is still text. */
const withTitles = (text: string): ReactNode[] =>
  text.split(/^\*\*([^*\n]+)\*\*$/m).map((part, i) => (i % 2 ? <strong key={i}>{part}</strong> : part));

/** How near to the end still counts as following it. */
const NEAR_PX = 24;

/** Plain text, never markup. It follows the end only while the reader is there. */
function Stream({ text, cut }: { text: string; cut: boolean }) {
  const { t } = useTranslation();
  const ref = useRef<HTMLElement>(null);
  const [following, setFollowing] = useState(true);
  useLayoutEffect(() => {
    const el = ref.current;
    if (el && following && text) el.scrollTop = el.scrollHeight;
  }, [text, following]);
  return (
    <>
      {/* oxlint-disable-next-line jsx-a11y/no-noninteractive-tabindex -- a scrollable text must be reachable by keyboard (WCAG 2.1.1) */}
      <section ref={ref} className="thinking-text" tabIndex={0} aria-label={t("thinking.title")}
        onScroll={({ currentTarget: el }) => setFollowing(el.scrollHeight - el.scrollTop - el.clientHeight < NEAR_PX)}>
        {cut && <span className="muted">{`${t("thinking.cut")}\n`}</span>}
        {withTitles(text)}
      </section>
      {!following && (
        <Button variant="ghost" size="sm" onClick={() => { setFollowing(true); ref.current?.focus({ preventScroll: true }); }}>
          {t("thinking.toEnd")}
        </Button>
      )}
    </>
  );
}

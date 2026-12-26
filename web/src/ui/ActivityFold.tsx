import { createContext, useId, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "./Button";
import { formatDuration } from "./format";
import { Icon } from "./Icon";
import { agentFailedIcon } from "./ownIcons";
import { closedIcon, doneIcon } from "./icons";
import { Spinner } from "./Spinner";

/** What kind of work a row is: the agent's thinking, a tool it called (a command, a file edit), or a step of its plan. */
export type ActivityKind = "thinking" | "tool" | "step";
export type ActivityStatus = "running" | "done" | "failed";

/** Inside the body of a fold: what is there is folded already, so a group in it (ui/ToolCalls) adds no fold of its own. */
export const InFold = createContext(false);
/** Plain output longer than this many lines is folded under a button (as `--code-fold-height` is this many lines high). */
export const OUTPUT_FOLD_LINES = 12;

/**
 * One row of what the agent did on its way to an answer — its thinking, a tool call, a step (KIN-429, KIN-484) — as in
 * an IDE's agent panel: one quiet line (title, status, duration, the latest line; KIN-677: no icon of its kind, the title says it), its body shut until opened.
 * A disclosure button (APG): `aria-expanded`/`aria-controls`, Enter and Space; the state lives here, so a row the reader
 * opened stays open while its content streams in. The body stays mounted (`hidden`), the row's height is one line either
 * way, so nothing jumps. Everything is text: a title, summary or body is never read as markup. Opening is instant: no
 * height animation to move the list under a streaming answer; the chevron's turn stops with reduced motion (motion.css).
 * `status`: the spinner, a check or a cross, also said in words and with the duration in the button's name. Controlled
 * with `open` + `onOpenChange` when the screen remembers the choice. `failed`: words on what failed inside ("1 failed"),
 * with the cross, never cut. `bare`: no row, only the body, always shown: what may become a fold later keeps its place in
 * the tree, and so its state and the focus.
 */
export function ActivityFold({ title, summary, kind = "thinking", status, live, durationMs, failed, bare, open, onOpenChange, defaultOpen = false, children }: {
  title: string;
  summary?: string;
  kind?: ActivityKind;
  status?: ActivityStatus;
  /** Shorthand for `status="running"`. */
  live?: boolean;
  durationMs?: number;
  failed?: string;
  bare?: boolean;
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  defaultOpen?: boolean;
  children: ReactNode;
}) {
  const { t, i18n } = useTranslation();
  const id = useId();
  const [own, setOwn] = useState(defaultOpen);
  const shown = bare || (open ?? own);
  const state = status ?? (live ? "running" : undefined);
  return (
    <div className={`activity-fold activity-fold-${kind}${bare ? " activity-fold-bare" : ""}`} data-status={state}>
      {!bare && <button type="button" className="activity-fold-head" aria-expanded={shown} aria-controls={`${id}-body`}
        onClick={() => {
          if (open === undefined) setOwn(!shown);
          onOpenChange?.(!shown);
        }}>
        <Icon of={closedIcon} size={16} className="activity-fold-chevron" />
        <span className="activity-fold-title">{title}</span>
        {state && !(failed && state === "failed") && (
          <span className="activity-fold-status">
            {state === "running" ? <Spinner size="sm" /> : <Icon of={state === "done" ? doneIcon : agentFailedIcon} size={16} />}
            <span className="visually-hidden">{t(`chat.step.${state}`)}</span>
          </span>
        )}
        {failed && <span className="activity-fold-failed"><Icon of={agentFailedIcon} size={16} />{failed}</span>}
        {durationMs !== undefined && <span className="activity-fold-time">{formatDuration(durationMs, i18n.language)}</span>}
        {summary && <span className="activity-fold-summary">{summary}</span>}
      </button>}
      <div id={`${id}-body`} className="activity-fold-body" hidden={!shown}>
        <InFold value={true}>{children}</InFold>
      </div>
    </div>
  );
}

const lineCount = (text: string) => {
  let n = 1;
  for (let i = text.indexOf("\n"); i >= 0; i = text.indexOf("\n", i + 1)) n++;
  return n;
};

/**
 * The output of a tool (a command's text, a log), as text: kept whole in the page, its first lines shown when it is
 * long, with the button that opens the rest. The pane scrolls inside and takes the keyboard (WCAG 2.1.1).
 */
export function FoldedOutput({ text, label }: { text: string; label?: string }) {
  const { t } = useTranslation();
  const id = useId();
  const [open, setOpen] = useState(false);
  const lines = lineCount(text);
  const folds = lines > OUTPUT_FOLD_LINES;
  return (
    <div className={folds && !open ? "folded-output folded-output-shut" : "folded-output"}>
      {/* oxlint-disable-next-line jsx-a11y/no-noninteractive-tabindex -- a pane that may scroll must take the keyboard (axe scrollable-region-focusable); folded, it does not scroll */}
      <pre id={id} tabIndex={folds && !open ? undefined : 0} aria-label={label ?? t("chat.output")}>{text}</pre>
      {folds && (
        <Button variant="ghost" size="sm" aria-expanded={open} aria-controls={id} onClick={() => setOpen(!open)}>
          {open ? t("chat.codeShowFewer") : t("chat.codeShowAll", { count: lines })}
        </Button>
      )}
    </div>
  );
}

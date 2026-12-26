import { useTranslation } from "react-i18next";
import { Icon, type IconNode } from "./Icon";
import { ciCancelledIcon, errorIcon, inboxIcon, successIcon } from "./icons";

/** The way of every task, in order (KIN-689). */
export const STAGES = ["plan", "approval", "work", "review", "merge"] as const;
export type Stage = (typeof STAGES)[number];

/** How it goes at the current stage. All but `active` are told by a toned icon and a word. */
export type StageState = "active" | "needsYou" | "failed" | "stopped";

// The signs of these states everywhere (features/tasks/badges.tsx).
const SIGNS: Record<Exclude<StageState, "active">, { icon: IconNode; tone: string }> = {
  needsYou: { icon: inboxIcon, tone: "warning" },
  failed: { icon: errorIcon, tone: "danger" },
  stopped: { icon: ciCancelledIcon, tone: "neutral" },
};

/**
 * Where a task is (KIN-689): its five stages on one line, passed, current and ahead. In a narrow place only the name that
 * matters is seen; a screen reader always gets the whole list. `compact` is for a row of a list: five segments and
 * "3/5 · Work". A stage it does not know (a newer server) draws nothing rather than a guess, an unknown `state` reads as
 * `active`: a screen may pass what it got.
 */
export function StageTrack({ at, state = "active", compact = false }: {
  /** The current stage; "done" when all are behind (`state` says nothing then). */
  at: Stage | "done";
  state?: StageState;
  compact?: boolean;
}) {
  const { t } = useTranslation();
  const finished = at === "done";
  if (!finished && !STAGES.includes(at)) return null;
  const current = finished ? STAGES.length : STAGES.indexOf(at);
  const sign = finished || state === "active" || !Object.hasOwn(SIGNS, state) ? undefined : { ...SIGNS[state], word: t(`ui.stages.state_${state}`) };
  const place = (i: number) => (i < current ? "done" : i === current ? "current" : "ahead");

  if (compact) {
    const total = STAGES.length;
    const stage = finished ? t("ui.stages.finished") : [t(`ui.stages.${at}`), sign?.word].filter(Boolean).join(", ");
    const n = Math.min(current + 1, total);
    return (
      <span className="stage-short">
        <span className="stage-segments" data-tone={sign?.tone} aria-hidden="true">
          {STAGES.map((s, i) => <i key={s} data-is={place(i)} />)}
        </span>
        {sign && <Icon of={sign.icon} tone={sign.tone} className="stage-sign" size={14} />}
        <span className="stage-count" aria-hidden="true">{t("ui.stages.short", { n, total, stage })}</span>
        <span className="visually-hidden">{finished ? t("ui.stages.spokenFinished", { total }) : t("ui.stages.spoken", { n, total, stage })}</span>
      </span>
    );
  }

  return (
    <div className="stage-track">
      {/* The stylesheet takes the numbers away, and with them the list for VoiceOver: the role keeps it. */}
      {/* oxlint-disable-next-line jsx-a11y/no-redundant-roles */}
      <ol role="list" aria-label={t("ui.stages.label")} className="plain-list">
        {STAGES.map((s, i) => {
          const is = place(i);
          const name = t(`ui.stages.${s}`);
          const last = finished && i === STAGES.length - 1;
          const mark = last ? { icon: successIcon, tone: "success" } : is === "current" ? sign : undefined;
          return (
            <li key={s} data-is={is} data-shown={is === "current" || last || undefined} aria-current={is === "current" ? "step" : undefined}>
              {mark ? <Icon of={mark.icon} tone={mark.tone} className="stage-sign" size={16} /> : <i className="stage-mark" aria-hidden="true" />}
              <span className="stage-name" title={is === "current" || last ? name : undefined}>
                {name}
                {is !== "current" && <span className="visually-hidden">, {t(`ui.stages.${is}`)}</span>}
              </span>
              {is === "current" && sign && <> <span className="stage-word">{sign.word}</span></>}
            </li>
          );
        })}
      </ol>
    </div>
  );
}

import { useEffect } from "react";
import { useTranslation } from "react-i18next";
import { useLocation } from "react-router";
import type { Step, TaskDetail } from "../../api/types";
import { placeId, stepHash, useFeedPlace } from "../taskFeed/places";
import { AttemptRow, UsageValue } from "./AttemptRow";
import { ReviewSection } from "./ReviewSection";
import { AgentTimeValue, StepStateBadge } from "./badges";

/** Steps grouped into stages by dependency depth: a stage's steps can run in parallel once earlier stages succeeded. */
export function stages(steps: Step[]): Step[][] {
  const byKey = new Map(steps.map((s) => [s.key, s]));
  const depth = new Map<string, number>();
  const level = (s: Step, seen: Set<string>): number => {
    const known = depth.get(s.key);
    if (known !== undefined) return known;
    if (seen.has(s.key)) return 0; // a cycle cannot pass plan validation; never loop on bad data
    seen.add(s.key);
    const deps = s.dependsOn.map((k) => byKey.get(k)).filter((d): d is Step => d !== undefined);
    const n = deps.length === 0 ? 0 : 1 + Math.max(...deps.map((d) => level(d, seen)));
    depth.set(s.key, n);
    return n;
  };
  const out: Step[][] = [];
  for (const s of steps) (out[level(s, new Set())] ??= []).push(s);
  return out.filter(Boolean);
}

/** KIN-583: a link to one attempt (#attempt-…) opens it, and what it is folded in, and brings it into view. */
export function useAttemptLink() {
  const { hash } = useLocation();
  useEffect(() => {
    const el = hash.startsWith("#attempt-") ? document.getElementById(decodeURIComponent(hash.slice(1))) : null;
    if (!(el instanceof HTMLDetailsElement)) return;
    for (let x: Element | null = el; x; x = x.parentElement) if (x instanceof HTMLDetailsElement) x.open = true;
    el.scrollIntoView?.({ block: "start" });
    el.querySelector("summary")?.focus({ preventScroll: true });
  }, [hash]);
}

/** The steps with their attempts, logs and thinking: the classic page's tab and the workbench desk's (KIN-564). */
export function StepsSection({ d, isOwner }: { d: TaskDetail; isOwner: boolean }) {
  const { t } = useTranslation();
  const e = d.execution;
  useAttemptLink();
  useFeedPlace();
  return (
    <section aria-labelledby="task-steps" className="section">
      <h2 id="task-steps">{t("tasks.stepsTitle")}</h2>
      {!e ? (
        <p className="muted">{t("tasks.noExecution")}</p>
      ) : (
        <>
          <p>
            {t("tasks.execution")}: {t("tasks.executionValue", { state: t(`tasks.step_${e.state}`), revision: e.planRevision })} ·{" "}
            {t("tasks.agentTime")}: <AgentTimeValue ms={e.agentTime.ms} status={e.agentTime.status} />
            {e.usage && (
              <>
                {" · "}
                {t("tasks.usage")}: <UsageValue u={e.usage} />
              </>
            )}
          </p>
          {e.reason && <p className="muted">{e.reason}</p>}
          <ol className="stages">
            {stages(e.steps).map((stage, i) => (
              <li key={i}>
                <h3 className="heading-text">{t("tasks.stage", { n: i + 1 })}</h3>
                <ul className="card-list card-rows">
                  {stage.map((s) => (
                    <StepCard key={s.id} taskId={d.task.id} s={s} isOwner={isOwner} />
                  ))}
                </ul>
              </li>
            ))}
          </ol>
        </>
      )}
    </section>
  );
}

function StepCard({ taskId, s, isOwner }: { taskId: string; s: Step; isOwner: boolean }) {
  const { t } = useTranslation();
  return (
    <li className="card step-card" id={placeId(stepHash(s.id))} tabIndex={-1}>
      <div className="page-head">
        <h4>
          {s.title} <code className="muted">{s.key}</code>
        </h4>
        <StepStateBadge state={s.state} />
      </div>
      <p className="muted">
        {t("tasks.repository")}: <code>{s.repository}</code>
        {s.dependsOn.length > 0 && <> · {t("tasks.dependsOn", { keys: s.dependsOn.join(", ") })}</>}
        {s.waitReason && <> · {t(`tasks.block_${s.waitReason}`)}</>}
      </p>
      {s.reason && <p>{s.reason}</p>}
      {s.review && <ReviewSection review={s.review} stepKey={s.key} isOwner={isOwner} />}
      <p>
        {t("tasks.agentTime")}: <AgentTimeValue ms={s.agentTime.ms} status={s.agentTime.status} />
      </p>
      {s.attempts.length === 0 ? (
        <p className="muted">{t("tasks.noAttempts")}</p>
      ) : (
        <ul className="plain-list attempt-list" aria-label={t("tasks.attemptsCaption", { step: s.key })}>
          {s.attempts.map((a) => (
            <li key={a.number}>
              <AttemptRow taskId={taskId} stepId={s.id} a={a} isOwner={isOwner}
                verdict={s.review?.verdict?.attempt === a.number ? s.review.verdict : undefined} />
            </li>
          ))}
        </ul>
      )}
    </li>
  );
}

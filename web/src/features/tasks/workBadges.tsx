import { useTranslation } from "react-i18next";
import type { PlanningRun, PullRequest, TestStatus, Verdict } from "../../api/types";
import { Badge, type Tone } from "../../ui/Badge";

// KIN-277: the one set of badges for what happens inside a task — the header, the activity, the plan and the steps all
// use these. (The task, step and attempt states are in badges.tsx, which the first visit loads.)

const CI_TONE: Record<string, Tone> = { passed: "success", failed: "danger", pending: "info", none: "neutral" };
const MERGE_TONE: Record<string, Tone> = { merged: "success", failed: "danger", waiting: "neutral" };

/** A head without any check run (a repository without CI, KIN-105). */
export const noChecks = (p: PullRequest) => p.state === "open" && p.ci === "pending" && !!p.ciNoChecksSince;

/** A pull request's state in words: not open yet, or its CI and its merge. */
export function PrBadges({ p }: { p: PullRequest }) {
  const { t } = useTranslation();
  if (p.state !== "open") return <Badge tone={p.state === "failed" ? "danger" : "info"}>{t(`tasks.prState_${p.state}`)}</Badge>;
  const ci = noChecks(p) ? "noChecks" : (p.ci ?? "none");
  return (
    <>
      <Badge tone={CI_TONE[ci] ?? "warning"}>{t(`tasks.ci_${ci}`)}</Badge>
      {p.merge && <> <Badge tone={MERGE_TONE[p.merge] ?? "neutral"}>{t(`tasks.merge_${p.merge}`)}</Badge></>}
    </>
  );
}

/** What the independent reviewer said. */
export function VerdictBadge({ verdict }: { verdict: Verdict["verdict"] }) {
  const { t } = useTranslation();
  return <Badge tone={verdict === "approve" ? "success" : "warning"}>{t(`tasks.verdict_${verdict}`)}</Badge>;
}

const TESTS_TONE: Record<TestStatus, Tone> = { passed: "success", failed: "danger", missing: "warning", not_configured: "warning" };

export function TestsBadge({ status }: { status: TestStatus }) {
  const { t } = useTranslation();
  return <Badge tone={TESTS_TONE[status]}>{t(`tasks.tests_${status}`)}</Badge>;
}

const PLANNING_TONE: Record<PlanningRun["state"], Tone> = {
  PREPARING: "info", QUEUED: "neutral", RUNNING: "info", SUCCEEDED: "success", FAILED: "danger", CANCELLED: "neutral",
};

export function PlanningBadge({ state }: { state: PlanningRun["state"] }) {
  const { t } = useTranslation();
  return <Badge tone={PLANNING_TONE[state]}>{t(`tasks.planning_${state}`)}</Badge>;
}

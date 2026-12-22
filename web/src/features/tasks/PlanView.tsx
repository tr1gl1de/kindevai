import type { TFunction } from "i18next";
import { useId, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import type { PlanStep, RiskLevel, StepState, WaitReason } from "../../api/types";
import { Badge, type Tone } from "../../ui/Badge";
import type { IconNode } from "../../ui/Icon";
import { Markdown } from "../../ui/Markdown";
import { riskHighIcon, riskLowIcon, riskMediumIcon, riskNoneIcon } from "../../ui/ownIcons";
import { PathChips } from "../../ui/PathChips";
import { StepStateBadge } from "./badges";
import { Disclosure } from "../../ui/Disclosure";
import "./planView.css";

/** What a plan says, as both the task's revision and an approval's revision carry it. */
export interface PlanViewData {
  summary: string;
  risk: RiskLevel;
  maxParallel: number;
  steps: PlanStep[];
  contracts: string[];
  migrations: string[];
  tests: string[];
  docs: string[];
}

/** A step of the running plan: its state and, while it waits, for what (KIN-406 criterion 4). */
export interface StepLive {
  state: StepState;
  waitReason?: WaitReason;
}

/**
 * What stands in the way of a step's tools (KIN-405): `missing` tools no machine of the project has, or — with
 * `machine` — the one machine that holds the step's work lacks; `dropped` the platform left out (no machine can
 * report them); `help` how to install them (the blockers page's commands).
 */
export interface StepTools {
  missing: string[];
  /** The step is pinned to the machine that holds its work; `machine` is its name when the reader may see it. */
  pinned?: boolean;
  machine?: string;
  dropped?: string[];
  help?: ReactNode;
}

const IMPACT = ["contracts", "migrations", "tests", "docs"] as const;

/**
 * The steps in the order they can run: a step comes after every step it waits for, otherwise the plan's own order
 * stays. A step waiting for one the plan does not have waits for nothing; steps caught in a cycle follow the rest in
 * the plan's order (the server refuses such plans; the view must not loop on one).
 */
export function orderSteps<S extends PlanStep>(steps: readonly S[]): S[] {
  const known = new Set(steps.map((s) => s.key));
  const done = new Set<string>();
  const left = [...steps];
  const out: S[] = [];
  while (left.length > 0) {
    const i = left.findIndex((s) => s.dependsOn.every((d) => done.has(d) || !known.has(d)));
    if (i < 0) break;
    const [next] = left.splice(i, 1);
    out.push(next!);
    done.add(next!.key);
  }
  return [...out, ...left];
}

const RISK: Record<RiskLevel, { icon: IconNode; tone: Tone }> = {
  L0: { icon: riskNoneIcon, tone: "neutral" },
  L1: { icon: riskLowIcon, tone: "neutral" },
  L2: { icon: riskMediumIcon, tone: "warning" },
  L3: { icon: riskHighIcon, tone: "danger" },
};

/** The plan's risk in words with its own icon (never colour alone). */
export function PlanRiskBadge({ risk }: { risk: RiskLevel }) {
  const { t } = useTranslation();
  return (
    <Badge tone={RISK[risk].tone} icon={RISK[risk].icon} className={`risk-${risk}`}>
      {t(`planView.risk_${risk}`)}
    </Badge>
  );
}

const parallel = (t: TFunction, n: number) => (n === 1 ? t("planView.oneAtATime") : t("planView.parallel", { count: n }));

type Level = 3 | 4;
const Heading = ({ level, id, children }: { level: Level; id: string; children: ReactNode }) =>
  level === 3 ? <h3 id={id}>{children}</h3> : <h4 id={id}>{children}</h4>;

/**
 * The plan to read (KIN-406): its summary, risk and parallelism; the steps in the order they run, each with its
 * repository, role, the steps it waits for, its files (folded after a few) and tools; then the impact beyond the code.
 * Every text the agent wrote is untrusted Markdown (ui/Markdown). `header={false}` where the page already shows the
 * summary and the risk (the approval's decision). `level`: the level of its headings under the page's own.
 */
export function PlanView({ plan, header = true, level = 3, live, tools }: {
  plan: PlanViewData;
  header?: boolean;
  level?: Level;
  /** By step key, once the plan runs: each step's state and what it waits for. */
  live?: Record<string, StepLive>;
  /** By step key: the tools in its way (KIN-405), shown marked among the step's tools. */
  tools?: Record<string, StepTools>;
}) {
  const { t } = useTranslation();
  const ordered = orderSteps(plan.steps);
  const number = new Map(ordered.map((s, i) => [s.key, i + 1]));
  const impact = IMPACT.filter((k) => plan[k].length > 0);
  const impactId = useId();
  return (
    <div className="plan-view">
      {header && (
        <div className="plan-head">
          <Markdown text={plan.summary} />
          <p className="plan-facts">
            <PlanRiskBadge risk={plan.risk} />
            <span className="muted">{parallel(t, plan.maxParallel)}</span>
          </p>
        </div>
      )}
      {!header && <p className="muted plan-facts">{parallel(t, plan.maxParallel)}</p>}
      {ordered.length > 0 && (
        <ol className="plan-steps" aria-label={t("planView.stepsLabel")}>
          {ordered.map((s, i) => (
            <Step key={s.key} step={s} n={i + 1} after={afterNumbers(s, number)} live={live?.[s.key]} tools={tools?.[s.key]} />
          ))}
        </ol>
      )}
      {impact.length > 0 && (
        <section className="plan-impact" aria-labelledby={impactId}>
          <Heading level={level} id={impactId}>
            {t("planView.impactTitle")}
          </Heading>
          <dl>
            {impact.map((k) => (
              <div key={k} className="plan-impact-group">
                <dt>{t(`tasks.impact_${k}`)}</dt>
                <dd>
                  <ul>
                    {plan[k].map((x, i) => (
                      // The agent may repeat an item: the position keeps the keys apart.
                      <li key={`${i}:${x}`}>
                        <Markdown inline text={x} />
                      </li>
                    ))}
                  </ul>
                </dd>
              </div>
            ))}
          </dl>
        </section>
      )}
    </div>
  );
}

/** The numbers of the steps this one waits for, in order; a step the plan lacks keeps its key and comes after them. */
export const afterNumbers = (s: PlanStep, number: Map<string, number>): (number | string)[] => {
  const known = s.dependsOn.flatMap((d) => (number.has(d) ? [number.get(d)!] : [])).sort((a, b) => a - b);
  const unknown = s.dependsOn.filter((d) => !number.has(d)).sort();
  return [...known, ...unknown];
};

function facts(t: TFunction, s: PlanStep, after: (number | string)[]) {
  return [
    s.key,
    s.repository,
    t(s.role === "reviewer" ? "tasks.role_reviewer" : "tasks.role_implementer"),
    after.length > 0 && t("planView.after", { count: after.length, steps: after.join(", ") }),
  ].filter(Boolean).join(" · ");
}

/** Why a step waits, in words; a machine it waits for names the tools in its way and, for a pinned step, the machine. */
function waitText(t: TFunction, reason: WaitReason, tools?: StepTools) {
  const why = t(`tasks.block_${reason}`);
  if (reason !== "runner" || !tools?.missing.length) return why;
  const list = tools.missing.join(", ");
  if (tools.machine) return t("planView.waitToolsOn", { reason: why, machine: tools.machine, tools: list });
  return tools.pinned ? t("planView.waitToolsPinned", { reason: why, tools: list }) : t("planView.waitTools", { reason: why, tools: list });
}

function Step({ step: s, n, after, live, tools: notes }: { step: PlanStep; n: number; after: (number | string)[]; live?: StepLive; tools?: StepTools }) {
  const { t } = useTranslation();
  const missing = notes?.missing ?? [];
  const dropped = notes?.dropped ?? [];
  const tools = [...new Set([...s.capabilities, ...missing, ...dropped])];
  const lacking = new Set([...missing, ...dropped]);
  const toolLabel = (tool: string) =>
    missing.includes(tool)
      ? notes?.machine
        ? t("planView.toolMissingOn", { tool, machine: notes.machine })
        : notes?.pinned ? t("planView.toolMissingPinned", { tool }) : t("planView.toolMissing", { tool })
      : t("planView.toolDropped", { tool });
  const waiting = live?.state === "WAITING";
  return (
    <li className="plan-step">
      <span className="plan-step-number" aria-hidden="true">
        {n}
      </span>
      <div className="plan-step-body">
        <p className="plan-step-title">
          <Markdown inline text={s.title} />
        </p>
        <p className="plan-step-facts muted small">{facts(t, s, after)}</p>
        {live && (
          <p className="row plan-step-state small">
            <StepStateBadge state={live.state} />
            {waiting && live.waitReason && <span>{waitText(t, live.waitReason, notes)}</span>}
          </p>
        )}
        {waiting && missing.length > 0 && notes?.help && (
          <Disclosure className="plan-step-help" title={t("planView.howToInstall")}>
            {notes.help}
          </Disclosure>
        )}
        {!!s.reads?.length && <p className="muted small">{t("tasks.reads", { repositories: s.reads.join(", ") })}</p>}
        <div className="plan-step-row">
          <span className="plan-step-label small">{t("planView.files")}</span>
          {s.scope.length === 0 ? (
            <span className="muted small">{t("tasks.scopeNone")}</span>
          ) : s.scope.length === 1 && s.scope[0] === "." ? (
            <span className="small">{t("approvals.wholeRepository")}</span>
          ) : (
            <PathChips items={s.scope} label={t("planView.filesOf", { n })} />
          )}
        </div>
        {tools.length > 0 && (
          <div className="plan-step-row">
            <span className="plan-step-label small">{t("planView.tools")}</span>
            <PathChips items={tools} label={t("planView.toolsOf", { n })} missing={lacking}
              missingLabel={toolLabel} />
          </div>
        )}
      </div>
    </li>
  );
}

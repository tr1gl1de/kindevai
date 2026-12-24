import { useState, type ReactNode } from "react";
import { TechnicalDetails } from "../../ui/TechnicalDetails";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { AgentUsage, Attempt, Verdict } from "../../api/types";
import { Name } from "../../ui/CliText";
import { RelativeTime } from "../../ui/RelativeTime";
import { agentLabel } from "../../ui/labels";
import { useMachineName } from "../runners/queries";
import { AttemptThinking } from "../thinking/ThinkingBlock";
import { AttemptLog } from "./AttemptLog";
import { AttemptWorkspace } from "./AttemptWorkspace";
import { RuleFiles } from "./RuleFiles";
import { AgentTimeValue, AttemptStateBadge } from "./badges";
import { VerdictBadge } from "./workBadges";
import { numberFormat } from "../../ui/intl";
import { FieldError } from "../../ui/FieldError";
import { Disclosure } from "../../ui/Disclosure";

/** Where an attempt's log and workspace are read from. */
export interface AttemptRef {
  taskId: string;
  stepId: string;
  fence: number;
  number: number;
  live: boolean;
  /** The AI CLI that runs it, to follow its thinking (KIN-371). */
  agent?: string;
}

/**
 * One attempt is one line that opens (KIN-277): the line says what ran and how it went, the facts, the log and the
 * workspace are inside. They load only when opened, so a long page does not poll every attempt.
 */
export function AttemptDisclosure({ line, facts, of: { agent, ...of }, id }: {
  line: ReactNode;
  facts?: ReactNode;
  of: AttemptRef;
  /** What a link to the attempt names (KIN-583). */
  id?: string;
}) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  return (
    <Disclosure id={id} className="attempt-details" open={open} onOpenChange={setOpen} title={<span className="attempt-line">{line}</span>}>
      {open && (
        <div className="attempt-body">
          {facts}
          <AttemptThinking taskId={of.taskId} stepId={of.stepId} fence={of.fence} live={of.live} agent={agent} />
          <p className="attempt-part">{t("tasks.logTitle")}</p>
          <AttemptLog {...of} />
          <p className="attempt-part">{t("tasks.wsTitle")}</p>
          <AttemptWorkspace {...of} />
        </div>
      )}
    </Disclosure>
  );
}

/**
 * An attempt of a plan step. An error stays in view under the line: nobody should have to open it to learn what failed.
 * In the desk's feed (`foldError`) it is another program's text on demand only (KIN-393), and not said again when the
 * header already holds the same words.
 */
export function AttemptRow({ taskId, stepId, a, step, verdict, isOwner, inLog, foldError }: {
  taskId: string;
  stepId: string;
  a: Attempt;
  /** The step's title, where the line does not stand under its step. */
  step?: string;
  /** The review this attempt gave. */
  verdict?: Verdict;
  isOwner: boolean;
  /** Inside the activity's live region: a running time would be read out on every refresh, so it waits for the end. */
  inLog?: boolean;
  foldError?: { told?: string };
}) {
  const { t } = useTranslation();
  const live = a.state === "RUNNING" || a.state === "UNKNOWN";
  const role = a.role === "reviewer" ? t("taskPage.reviewRound", { n: (a.round ?? 0) + 1 })
    : a.role === "publisher" ? t("tasks.rolePublisher")
    : a.role && a.round ? t("taskPage.fixRound", { n: a.round }) : null;
  return (
    <>
      <AttemptDisclosure
        id={`attempt-${stepId}-${a.number}`}
        of={{ taskId, stepId, fence: a.fence, number: a.number, live, agent: a.agent }}
        line={
          <>
            <span>
              {step ? t("taskPage.ev_attempt", { step, n: a.number }) : t("tasks.attemptN", { n: a.number })}
              {role && <span className="muted"> · {role}</span>}
              {/* The publisher's agent is its own git push: the role already says it (KIN-202). */}
              {a.agent && a.role !== "publisher" && <span className="muted"> · {agentLabel(t, a.agent)}</span>}
            </span>
            {a.workStatus !== "none" && !(inLog && a.workStatus === "running") && <AgentTimeValue ms={a.workMs} status={a.workStatus} />}
            <AttemptStateBadge state={a.state} />
            {verdict && <VerdictBadge verdict={verdict.verdict} />}
          </>
        }
        facts={
          <dl className="details">
            <dt>{t("tasks.runner")}</dt>
            <dd><RunnerRef id={a.runnerId} isOwner={isOwner} /></dd>
            <dt>{t("tasks.colStarted")}</dt>
            <dd><RelativeTime iso={a.workStartedAt ?? a.startedAt} /></dd>
            {a.usage && (
              <>
                <dt>{t("tasks.usage")}</dt>
                <dd><UsageValue u={a.usage} /></dd>
              </>
            )}
            {(a.session || a.cliVersion || a.model) && (
              <>
                <dt>{t("tasks.colAgent")}</dt>
                <dd>
                  {[a.model, a.session && t("tasks.usageSession", { session: a.session }), a.cliVersion && t("tasks.usageVersion", { version: a.cliVersion })]
                    .filter(Boolean)
                    .join(" · ")}
                </dd>
              </>
            )}
            {(a.rules?.length || a.rulesMore || a.machineRulesHidden) ? (
              <>
                <dt>{t("tasks.ruleFiles")}</dt>
                <dd><RuleFiles files={a.rules ?? []} more={a.rulesMore ?? 0} hidden={a.machineRulesHidden ?? 0} /></dd>
              </>
            ) : null}
          </dl>
        }
      />
      {a.interruptPending && <output className="muted attempt-note">{t("tasks.attemptInterruptPending")}</output>}
      {a.interrupted && <p className="muted attempt-note">{t("tasks.attemptInterrupted")}</p>}
      {a.error && !foldError && <FieldError className="attempt-error">{a.error}</FieldError>}
      {a.error && foldError && a.error !== foldError.told && <TechnicalDetails>{a.error}</TechnicalDetails>}
    </>
  );
}

/** Machine pages are the Owner's only. */
function RunnerRef({ id, isOwner }: { id: string; isOwner: boolean }) {
  const name = useMachineName(id, isOwner);
  return isOwner ? <Link to={`/machines/${encodeURIComponent(id)}`} className="tap-link"><Name>{name}</Name></Link> : <code>{name}</code>;
}

/** AI CLI usage (KIN-79): total tokens, cost and turns; the token breakdown in the title. */
export function UsageValue({ u }: { u: AgentUsage }) {
  const { t, i18n } = useTranslation();
  const n = numberFormat(i18n.language);
  const cost = numberFormat(i18n.language, { style: "currency", currency: "USD", maximumFractionDigits: 4 });
  const tokens = u.inputTokens + u.outputTokens + u.cacheReadTokens + u.cacheWriteTokens;
  return (
    <span
      title={t("tasks.usageTitle", {
        input: n.format(u.inputTokens),
        output: n.format(u.outputTokens),
        cacheRead: n.format(u.cacheReadTokens),
        cacheWrite: n.format(u.cacheWriteTokens),
      })}
    >
      {t("tasks.usageValue", { tokens: n.format(tokens), cost: cost.format(u.costUsd), turns: n.format(u.turns) })}
    </span>
  );
}

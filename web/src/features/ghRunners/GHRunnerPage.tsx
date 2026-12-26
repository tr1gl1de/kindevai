import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useParams } from "react-router";
import { isApiError } from "../../api/client";
import type { GHRunner, GovernorDecision } from "../../api/types";
import { Badge } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { Card, Section } from "../../ui/Card";
import { useMe } from "../identity/api";
import { Name } from "../../ui/CliText";
import { DescriptionList } from "../../ui/DescriptionList";
import { EmptyState, ErrorState, FormAlert, PageError, PageSkeleton } from "../../ui/feedback";
import { PageHeader } from "../../ui/PageHeader";
import { errorMessage, useLoadFailed, useShownData } from "../../ui/errors";
import { formatDateTime, formatDuration } from "../../ui/format";
import { formatGib } from "./limits";
import { numberFormat } from "../../ui/intl";
import { Meter, meterTone } from "../../ui/Meter";
import { RelativeTime } from "../../ui/RelativeTime";
import { useFirstLoad } from "../../ui/useFirstLoad";
import { Skeleton } from "../../ui/Skeleton";
import { cores, RUNNING } from "./model";
import { wantsRun } from "./runnerActions";
import { LOGS_WAIT_MS, logsAwaited, useGHRunner, useGHRunnerLogs, useGovernorDecisions, useRequestGHRunnerLogs, useNodeSchedule, useResourcePolicy } from "./api";
import { useServerNames } from "./GHRunnersPage";
import { opErrorMessage, ReasonLabel, StateBadge } from "./parts";
import { useRunnerActions } from "./RunnerActions";
import { RunnerNotice } from "./RunnerNotice";
import { DockerRisk, RunnerSettings } from "./RunnerSettings";
import { useRunners } from "../runners/queries";
import "./ghRunners.css";

/**
 * Owner-only (KIN-219): one GitHub runner — state and reason, actions, resources, logs and the governor's decisions;
 * KIN-220: its Docker mode's risk and its own limits, priority and schedule.
 */
export function GHRunnerPage() {
  const { t } = useTranslation();
  const { id = "" } = useParams();
  const runner = useGHRunner(id);
  const failed = useLoadFailed(runner);
  const back = { to: "/github-runners", label: t("ghRunners.back") };
  // The reason's text quotes the server's policy, and the head and the schedule's line name the machine and its
  // schedule: the page waits for them, so their arrival does not push the rest (KIN-271).
  const loading = useFirstLoad(runner, useResourcePolicy(runner.data?.nodeId ?? "", !!runner.data?.reason), useNodeSchedule(runner.data?.nodeId ?? "", !!runner.data && !runner.data.schedule), useRunners());
  if (runner.isPending || loading) return <PageSkeleton back={back} title={t("ghRunners.title")} />;
  if (isApiError(runner.error, "not_found")) {
    return <PageError title={t("ghRunners.title")} back={back} message={t("ghRunners.notFound")} />;
  }
  if (failed || !runner.data) {
    return <PageError title={t("ghRunners.title")} back={back} message={errorMessage(t, runner.error)} onRetry={() => void runner.refetch()} />;
  }
  return <RunnerView r={runner.data} />;
}

function RunnerView({ r }: { r: GHRunner }) {
  const { t, i18n } = useTranslation();
  const lng = i18n.language;
  const names = useServerNames();
  const server = names.get(r.nodeId);
  const actions = useRunnerActions(r);
  const me = useMe(false).data;
  const wanted = wantedPhrase(r);
  const removed = r.desired === "removed";
  const unit = t("ghPolicy.unitShort_gib");
  return (
    <>
      <PageHeader
        back={{ to: "/github-runners", label: t("ghRunners.back") }}
        title={r.name}
        status={
          // One badge (KIN-682): a lost registration needs the Owner and leads; anything else is words beside the state.
          r.registration === "lost" ? (
            <>
              <RegistrationBadge r={r} />
              <span className="muted">{t(`ghRunners.state_${r.actual}`, { defaultValue: r.actual })}</span>
            </>
          ) : (
            <>
              <StateBadge state={r.actual} />
              {r.registration !== "registered" && <span className="muted">{t(`ghRunners.registration_${r.registration}`)}</span>}
            </>
          )
        }
        action={actions.action}
        secondary={actions.secondary}
        menu={{ label: t("ghRunners.moreActions", { name: r.name }), items: actions.menu }}
      />
      <p className="muted gh-summary">
        <Name>{r.repository}</Name> ·{" "}
        {server ? (
          <Link className="tap-link" to={`/machines/${encodeURIComponent(r.nodeId)}`}>
            {server}
          </Link>
        ) : (
          t("ghRunners.unknownServer")
        )}
        {wanted && ` · ${t(`ghRunners.wanted_${wanted}`)}`}
      </p>
      {r.operation && (
        <output className="gh-op">
          <p>
            <strong>{t("ghRunners.operationRunning", { op: t(`ghRunners.op_${r.operation.op}`, { defaultValue: r.operation.op }) })}</strong>{" "}
            <RelativeTime iso={r.operation.since} />
          </p>
          <p className="muted">{t("ghRunners.operationRunningHint")}</p>
        </output>
      )}
      <FormAlert message={actions.error} />
      <RunnerNotice r={r} />
      {/* KIN-643: a risk of the Docker mode is never folded away. */}
      <DockerRisk r={r} />
      {actions.dialogs}
      {!removed && <RunnerSettings r={r} />}
      <div className="gh-columns">
        <Card flat title={t("ghRunners.usageTitle")}>
          <Usage r={r} />
        </Card>
        {/* KIN-643: what the runner is made of is read now and then; a risk of its Docker mode stays in the row. */}
        <Section title={t("ghRunners.detailsTitle")} fold={{ rememberAs: me ? `ghRunner.details.${me.id}` : undefined, summary: <span>{r.image}</span> }}>
          <DescriptionList
            items={[
              {
                label: t("ghRunners.colLabels"),
                value: r.labels.length ? (
                  <ul className="plain-list tags gh-labels">
                    {r.labels.map((l) => (
                      <li key={l}>
                        <code>{l}</code>
                      </li>
                    ))}
                  </ul>
                ) : (
                  t("ghRunners.noLabels")
                ),
              },
              { label: t("ghRunners.image"), value: r.image, mono: true },
              { label: t("ghRunners.dockerMode"), value: r.dockerMode },
              // A removed runner has no settings lines: its limits are told here.
              ...(removed
                ? [
                    { label: t("ghRunners.cpuLimitLabel"), value: t("ghRunners.cpuLimit", { cpu: cores(r.resources.cpuMillis, lng) }) },
                    { label: t("ghRunners.memoryLimitLabel"), value: formatGib(r.resources.memoryBytes, lng, unit) },
                    { label: t("ghRunners.colPriority"), value: r.priority },
                    { label: t("ghRunners.drainTimeout"), value: formatDuration(r.drainTimeoutSec * 1000, lng) },
                  ]
                : []),
              { label: t("ghRunners.colGitHub"), value: t(`ghRunners.registration_${r.registration}`) },
              ...(r.githubRunnerId ? [{ label: t("ghRunners.githubId"), value: r.githubRunnerId }] : []),
              { label: t("ghRunners.reportedAt"), value: r.reportedAt ? <RelativeTime iso={r.reportedAt} /> : t("ghRunners.neverReported") },
              { label: t("ghRunners.created"), value: formatDateTime(r.createdAt, lng) },
            ]}
          />
        </Section>
      </div>
      <Logs r={r} />
      <Events r={r} />
    </>
  );
}

/** What is wanted of the runner, said only when the state beside the title shows otherwise. */
function wantedPhrase(r: GHRunner) {
  if (r.desired === "removed") return "removed";
  const runs = RUNNING.includes(r.actual);
  if (wantsRun(r)) return runs ? undefined : "running";
  return runs ? "stopped" : undefined;
}

function RegistrationBadge({ r }: { r: GHRunner }) {
  const { t } = useTranslation();
  return (
    <Badge tone={r.registration === "registered" ? "success" : r.registration === "lost" ? "danger" : "neutral"}>
      {t(`ghRunners.registration_${r.registration}`)}
    </Badge>
  );
}

/** What the container uses now; its limits stand in the settings lines. */
function Usage({ r }: { r: GHRunner }) {
  const { t, i18n } = useTranslation();
  const lng = i18n.language;
  const unit = t("ghPolicy.unitShort_gib");
  const limit = r.resources.memoryBytes;
  const pct = r.usage && limit > 0 ? (r.usage.memoryBytes / limit) * 100 : null;
  return (
    <>
      <DescriptionList
        items={[
          {
            label: t("ghRunners.cpuUsageLabel"),
            value: r.usage ? t("ghRunners.cpuOfServer", { percent: numberFormat(lng, { maximumFractionDigits: 1 }).format(r.usage.cpuPercent) }) : t("ghRunners.usageUnknown"),
          },
        ]}
      />
      <Meter
        label={t("ghRunners.memoryUsageLabel")}
        value={pct}
        valueText={r.usage ? t("ghRunners.usageMemory", { used: formatGib(r.usage.memoryBytes, lng, unit), limit: formatGib(limit, lng, unit) }) : t("ghRunners.usageUnknown")}
        tone={meterTone(pct)}
      />
    </>
  );
}

/** The container's log tail: fetched on demand from the server (masked there), then shown as plain text. */
function Logs({ r }: { r: GHRunner }) {
  const { t } = useTranslation();
  const logs = useGHRunnerLogs(r.id);
  const request = useRequestGHRunnerLogs(r.id);
  const [error, setError] = useState<string>();
  // Re-render when the wait for a requested tail runs out, so "no answer" replaces the spinner.
  const [, setTick] = useState(0);
  const at = logs.data?.pending && logs.data.at ? Date.parse(logs.data.at) : null;
  useEffect(() => {
    if (at === null) return;
    const left = at + LOGS_WAIT_MS - Date.now();
    if (left <= 0) return;
    const h = setTimeout(() => setTick((n) => n + 1), left + 50);
    return () => clearTimeout(h);
  }, [at]);
  const awaited = logsAwaited(logs.data);
  const data = useShownData(logs);
  const pending = request.isPending || awaited;
  const noAnswer = !request.isPending && !!logs.data?.pending && !awaited;
  async function fetchLogs() {
    setError(undefined);
    try {
      await request.mutateAsync();
    } catch (e) {
      setError(opErrorMessage(t, e));
    }
  }
  return (
    <Card
      flat
      title={t("ghRunners.logsTitle")}
      className="page-section"
      actions={
        <Button size="sm" onClick={() => void fetchLogs()} loading={pending} loadingText={t("ghRunners.logsFetching")}>
          {t("ghRunners.logsFetch")}
        </Button>
      }
    >
      <FormAlert message={error ?? (noAnswer ? t("ghRunners.logsNoAnswer") : undefined)} />
      {logs.isPending ? (
        <Skeleton lines={3} />
      ) : !data ? (
        <ErrorState message={errorMessage(t, logs.error)} onRetry={() => void logs.refetch()} />
      ) : data.data ? (
        <>
          <p className="muted">
            {data.at && (
              <>
                {t("ghRunners.logsAt")} <RelativeTime iso={data.at} />
              </>
            )}
            {data.truncated && <> · {t("ghRunners.logsTruncated")}</>}
          </p>
          {/* The tail is untrusted text: rendered as text only, scrollable, never as markup. */}
          {/* oxlint-disable-next-line jsx-a11y/no-noninteractive-tabindex -- a scrollable log must be reachable by keyboard (WCAG 2.1.1) */}
          <pre className="gh-log" tabIndex={0} aria-label={t("ghRunners.logsTitle")}>
            {data.data}
          </pre>
        </>
      ) : (
        <p className="muted">{t("ghRunners.logsEmpty")}</p>
      )}
    </Card>
  );
}

/** The governor's decisions about this runner and about its whole server (a server-wide hold affects it too). */
function Events({ r }: { r: GHRunner }) {
  const { t } = useTranslation();
  const q = useGovernorDecisions(r.nodeId);
  const data = useShownData(q);
  const failed = !data && q.isError;
  const mine = data?.filter((d) => !d.runnerId || d.runnerId === r.id);
  const me = useMe(false).data;
  const summary = failed ? <Badge tone="danger">{t("overview.integration_unknown")}</Badge> : mine && t("overview.summaryEvents", { count: mine.length });
  return (
    <Section title={t("ghRunners.eventsTitle")} fold={{ rememberAs: me ? `ghRunner.events.${me.id}` : undefined, summary, defaultOpen: failed || r.actual === "suspended" }}>
      <p className="muted">{t("ghRunners.eventsIntro")}</p>
      {failed ? (
        <ErrorState message={errorMessage(t, q.error)} onRetry={() => void q.refetch()} />
      ) : !mine ? (
        <Skeleton lines={3} />
      ) : mine.length === 0 ? (
        <EmptyState title={t("ghRunners.eventsEmpty")} mood="none" level={3} />
      ) : (
        <ol className="plain-list gh-timeline">
          {mine.map((d) => (
            <Decision key={d.id} d={d} />
          ))}
        </ol>
      )}
    </Section>
  );
}

// A decision of the past asks nothing of anyone: only the one that killed a job is tinted (KIN-682).
const DECISION_TONE = { suspend: "neutral", drain: "neutral", force_stop: "danger", start: "neutral", resume: "neutral", skip: "neutral" } as const;
type DecisionAction = keyof typeof DECISION_TONE;
const isAction = (a: string): a is DecisionAction => a in DECISION_TONE;

function Decision({ d }: { d: GovernorDecision }) {
  const { t } = useTranslation();
  const reason = d.reason === "recovered" ? t("ghRunners.reason_recovered") : <ReasonLabel reason={d.reason} />;
  return (
    <li className="gh-event">
      <RelativeTime iso={d.at} className="muted small" />
      <div>
        <Badge tone={isAction(d.action) ? DECISION_TONE[d.action] : "neutral"}>
          {isAction(d.action) ? t(`ghRunners.decision_${d.action}`) : d.action}
        </Badge>{" "}
        <span>{reason}</span>
        {d.detail && <span className="muted"> · {d.detail}</span>}
        {!d.runnerId && <span className="muted"> · {t("ghRunners.eventsServer")}</span>}
      </div>
    </li>
  );
}

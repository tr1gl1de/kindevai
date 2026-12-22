import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, useParams } from "react-router";
import { isApiError } from "../../api/client";
import type { GHRunner, GHRunnerOp, GovernorDecision } from "../../api/types";
import { Badge } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { Name } from "../../ui/CliText";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { DescriptionList } from "../../ui/DescriptionList";
import { EmptyState, ErrorState, FormAlert, PageError, PageSkeleton } from "../../ui/feedback";
import { PageHeader } from "../../ui/PageHeader";
import { errorMessage, useLoadFailed, useShownData } from "../../ui/errors";
import { formatDateTime, formatDuration } from "../../ui/format";
import { formatGib } from "./limits";
import { Meter, meterTone } from "../../ui/Meter";
import { useNotify } from "../../ui/notify";
import { RelativeTime } from "../../ui/RelativeTime";
import { useFirstLoad } from "../../ui/useFirstLoad";
import { Skeleton } from "../../ui/Skeleton";
import { Toolbar } from "../../ui/Toolbar";
import { LOGS_WAIT_MS, logsAwaited, useGHRunner, useGHRunnerLogs, useGHRunnerOp, useGovernorDecisions, useRequestGHRunnerLogs, useResourcePolicy } from "./api";
import { useServerNames } from "./GHRunnersPage";
import { canRun, cores, reasonCode } from "./model";
import { desiredLabel, opErrorMessage, ReasonLabel, reasonTexts, shownReason, StateBadge, suspendedAccount } from "./parts";
import { DockerRisk, RunnerSettings } from "./RunnerSettings";
import "./ghRunners.css";

/** The lifecycle actions in the order the page shows them; the dangerous ones ask first. */
const ACTIONS: { op: GHRunnerOp; key: string; hint?: "stop" | "drain" | "update" | "reregister" | "force_stop"; danger?: boolean }[] = [
  { op: "start", key: "start" },
  { op: "stop", key: "stop", hint: "stop" },
  { op: "drain", key: "drain", hint: "drain" },
  { op: "restart", key: "restart" },
  { op: "update", key: "update", hint: "update" },
  { op: "reregister", key: "reregister", hint: "reregister" },
  { op: "force-stop", key: "force_stop", hint: "force_stop", danger: true },
  { op: "remove", key: "remove", danger: true },
];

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
  // The reason's text quotes the server's policy: the page waits for it, so the text does not push the rest (KIN-271).
  const loading = useFirstLoad(runner, useResourcePolicy(runner.data?.nodeId ?? "", !!runner.data?.reason));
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
  return (
    <>
      <PageHeader
        back={{ to: "/github-runners", label: t("ghRunners.back") }}
        title={r.name}
        status={
          <>
            <StateBadge state={r.actual} />
            <Badge tone={r.registration === "registered" ? "success" : r.registration === "lost" ? "danger" : "neutral"}>
              {t(`ghRunners.registration_${r.registration}`)}
            </Badge>
          </>
        }
      />
      <p className="muted gh-summary">
        <Name>{r.repository}</Name> · <Name>{server ?? t("ghRunners.unknownServer")}</Name> ·{" "}
        {t("ghRunners.desiredVsActual", { desired: desiredLabel(t, r) })}
      </p>
      {r.installationSuspended && <SuspendedCard account={suspendedAccount(r)} />}
      {reasonCode(shownReason(r)) && <ReasonCard r={r} />}
      <Actions r={r} />
      <div className="gh-grid">
        <Card title={t("ghRunners.resourcesTitle")}>
          <Resources r={r} />
        </Card>
        <Card title={t("ghRunners.detailsTitle")}>
          <DescriptionList
            items={[
              { label: t("ghRunners.colRepo"), value: <Name>{r.repository}</Name> },
              { label: t("ghRunners.colServer"), value: server ? <Link className="tap-link" to={`/machines/${encodeURIComponent(r.nodeId)}`}>{server}</Link> : t("ghRunners.unknownServer") },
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
              { label: t("ghRunners.dockerMode"), value: <><span>{r.dockerMode}</span><DockerRisk r={r} /></> },
              { label: t("ghRunners.colPriority"), value: r.priority },
              { label: t("ghRunners.drainTimeout"), value: formatDuration(r.drainTimeoutSec * 1000, lng) },
              ...(r.githubRunnerId ? [{ label: t("ghRunners.githubId"), value: r.githubRunnerId }] : []),
              { label: t("ghRunners.reportedAt"), value: r.reportedAt ? <RelativeTime iso={r.reportedAt} /> : t("ghRunners.neverReported") },
              { label: t("ghRunners.created"), value: formatDateTime(r.createdAt, lng) },
            ]}
          />
        </Card>
      </div>
      {r.desired !== "removed" && <RunnerSettings r={r} />}
      <Logs r={r} />
      <Events r={r} />
    </>
  );
}

/** KIN-619: the account suspended the GitHub App; only its owner lifts that, on GitHub. */
function SuspendedCard({ account }: { account: string }) {
  const { t } = useTranslation();
  return (
    <Card title={t("ghRunners.suspendedTitle")} tone="warn" className="page-section gh-reason-card">
      <p>{t("ghRunners.suspendedWhy", { account })}</p>
      <h3 className="heading-text gh-resume-title">{t("ghRunners.howToResume")}</h3>
      <p>{t("ghRunners.suspendedResume", { account })}</p>
    </Card>
  );
}

/** KIN-219 AC 1: why the runner is not running and what brings it back, with the server policy's thresholds. */
function ReasonCard({ r }: { r: GHRunner }) {
  const { t, i18n } = useTranslation();
  const policy = useResourcePolicy(r.nodeId);
  const texts = reasonTexts(t, i18n.language, r.reason, policy.data?.policy);
  if (!texts) return null;
  const danger = r.actual === "failed" || r.actual === "offline";
  const manual = r.reason === "manual";
  return (
    <Card title={t("ghRunners.reasonTitle")} tone={manual ? undefined : "warn"} className="page-section gh-reason-card">
      <p className="gh-reason-label">
        <Badge tone={danger ? "danger" : manual ? "neutral" : "warning"}>
          <ReasonLabel reason={r.reason} />
        </Badge>
      </p>
      {policy.isPending ? (
        <Skeleton lines={2} />
      ) : (
        <>
          {texts.why && <p>{texts.why}</p>}
          <h3 className="heading-text gh-resume-title">{t("ghRunners.howToResume")}</h3>
          <p>{texts.resume}</p>
        </>
      )}
      {r.reasonDetail && <p className="muted">{t("ghRunners.reasonDetail", { detail: r.reasonDetail })}</p>}
    </Card>
  );
}

/** The lifecycle actions: disabled while an operation runs (409 operation_in_progress is explained, too). */
function Actions({ r }: { r: GHRunner }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const op = useGHRunnerOp(r.id);
  const [confirm, setConfirm] = useState<GHRunnerOp | null>(null);
  // KIN-223: the start of a dind runner of a public repository was refused until the Owner accepts the risk.
  const [askPublicDind, setAskPublicDind] = useState(false);
  const [error, setError] = useState<string>();
  const label = (o: GHRunnerOp) => t(`ghRunners.action_${o === "force-stop" ? "force_stop" : o}`);

  async function run(o: GHRunnerOp, publicDind = false) {
    setError(undefined);
    try {
      await op.mutateAsync(publicDind && o === "start" ? { op: "start", confirmPublicDind: true } : o);
      notify(t("ghRunners.queued", { action: label(o), name: r.name }));
    } catch (e) {
      if (o === "start" && !publicDind && isApiError(e, "public_repository_dind")) setAskPublicDind(true);
      else setError(opErrorMessage(t, e));
    } finally {
      setConfirm(null);
    }
  }

  const running = r.operation;
  return (
    <section className="page-section" aria-labelledby="gh-actions">
      <h2 id="gh-actions" className="visually-hidden">
        {t("ghRunners.actionsTitle")}
      </h2>
      {running && (
        <output className="gh-op">
          <p>
            <strong>{t("ghRunners.operationRunning", { op: t(`ghRunners.op_${running.op}`, { defaultValue: running.op }) })}</strong>{" "}
            <RelativeTime iso={running.since} />
          </p>
          <p className="muted">{t("ghRunners.operationRunningHint")}</p>
        </output>
      )}
      <FormAlert message={error} />
      <Toolbar label={t("ghRunners.actionsLabel", { name: r.name })} className="actions">
        {ACTIONS.map((a) => (
          <Button
            key={a.op}
            size="sm"
            variant={a.danger ? "danger" : undefined}
            disabled={!canRun(r, a.op) || op.isPending}
            title={a.hint ? t(`ghRunners.hint_${a.hint}`) : undefined}
            aria-describedby={a.hint ? `gh-hint-${a.hint}` : undefined}
            onClick={() => (a.danger ? setConfirm(a.op) : void run(a.op))}
          >
            {label(a.op)}
          </Button>
        ))}
      </Toolbar>
      {/* The hints of the actions, for keyboard, touch and screen reader users (the title shows only on hover). */}
      <ul className="plain-list gh-hints muted">
        {ACTIONS.filter((a) => a.hint).map((a) => (
          <li key={a.op} id={`gh-hint-${a.hint}`}>
            <strong>{label(a.op)}:</strong> {t(`ghRunners.hint_${a.hint!}`)}
          </li>
        ))}
      </ul>
      {confirm && (
        <ConfirmDialog
          title={t(confirm === "remove" ? "ghRunners.confirmRemoveTitle" : "ghRunners.confirmForceStopTitle", { name: r.name })}
          text={t(
            confirm !== "remove" ? "ghRunners.confirmForceStopText" : r.installationSuspended ? "ghRunners.confirmRemoveSuspendedText" : "ghRunners.confirmRemoveText",
          )}
          confirmLabel={label(confirm)}
          cancelLabel={t("ghRunners.cancel")}
          busy={op.isPending}
          onConfirm={() => void run(confirm)}
          onCancel={() => setConfirm(null)}
        />
      )}
      {askPublicDind && (
        <ConfirmDialog
          title={t("ghRunners.publicDindTitle", { name: r.name })}
          text={t("ghRunners.publicDindText", { repository: r.repository })}
          confirmLabel={t("ghRunners.publicDindConfirm")}
          cancelLabel={t("ghRunners.cancel")}
          busy={op.isPending}
          onConfirm={() => {
            setAskPublicDind(false);
            void run("start", true);
          }}
          onCancel={() => setAskPublicDind(false)}
        />
      )}
    </section>
  );
}

/** Limits (what the container may use) and usage (what it uses now), never mixed. */
function Resources({ r }: { r: GHRunner }) {
  const { t, i18n } = useTranslation();
  const lng = i18n.language;
  const limit = r.resources.memoryBytes;
  const pct = r.usage && limit > 0 ? (r.usage.memoryBytes / limit) * 100 : null;
  return (
    <>
      <DescriptionList
        items={[
          { label: t("ghRunners.cpuLimitLabel"), value: t("ghRunners.cpuLimit", { cpu: cores(r.resources.cpuMillis, lng) }) },
          { label: t("ghRunners.memoryLimitLabel"), value: formatGib(limit, lng, t("ghPolicy.unitShort_gib")) },
          {
            label: t("ghRunners.cpuUsageLabel"),
            value: r.usage ? t("ghRunners.usageCpu", { percent: Math.round(r.usage.cpuPercent * 10) / 10 }) : t("ghRunners.usageUnknown"),
          },
        ]}
      />
      <Meter
        label={t("ghRunners.memoryUsageLabel")}
        value={pct}
        valueText={
          r.usage
            ? t("ghRunners.usageMemory", { used: formatGib(r.usage.memoryBytes, lng, t("ghPolicy.unitShort_gib")), limit: formatGib(limit, lng, t("ghPolicy.unitShort_gib")) })
            : t("ghRunners.usageUnknown")
        }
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
  return (
    <Card title={t("ghRunners.eventsTitle")} className="page-section">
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
    </Card>
  );
}

const DECISION_TONE = { suspend: "warning", drain: "warning", force_stop: "danger", start: "success", resume: "success", skip: "neutral" } as const;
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

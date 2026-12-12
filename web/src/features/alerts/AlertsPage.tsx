import { useCallback, useState } from "react";
import { useTranslation } from "react-i18next";
import type { Alert, AlertAction, AlertSeverity } from "../../api/types";
import { LevelBadge } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { DataTable, type Column, DENSE_LIST_BELOW } from "../../ui/DataTable";
import { FilterBar } from "../../ui/FilterBar";
import { Segmented } from "../../ui/Segmented";
import { EmptyState, ErrorState, FormAlert, PageHeading } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { useNotify } from "../../ui/notify";
import { AnalysisDialog, AnalysisStatus } from "./AnalysisDialog";
import { useAlertAction, useAlerts, type AlertFilter } from "./api";
import { Skeleton } from "../../ui/Skeleton";
import { RelativeTime } from "../../ui/RelativeTime";
import { Intro } from "../../ui/Intro";
import { NameText } from "../../ui/CliText";
import { Menu } from "../../ui/Menu";
import type { TFunction } from "i18next";
import { agentLabel } from "../../ui/labels";
import { windowLabel } from "../runners/usage";

const filters: AlertFilter[] = ["active", "all"];

/**
 * Alert Center: anomalies the platform found. The Owner sees platform alerts (runners, storage) and every project;
 * other users see their projects' alerts. Alert First: nothing acts on an alert automatically.
 */
export function AlertsPage() {
  const { t } = useTranslation();
  const [filter, setFilter] = useState<AlertFilter>("active");
  const list = useAlerts(filter);
  return (
    <>
      <PageHeading>{t("alerts.title")}</PageHeading>
      <Intro text={t("alerts.intro")} more={t("alerts.introMore")} />
      <FilterBar
        label={t("alerts.filters")}
        lead={
          <Segmented
            label={t("alerts.filterLabel")}
            value={filter}
            onChange={setFilter}
            options={filters.map((f) => ({ value: f, label: t(`alerts.filter_${f}`) }))}
          />
        }
      />
      {list.isPending ? (
        <Skeleton variant="table" columns={4} />
      ) : list.isError ? (
        <ErrorState message={errorMessage(t, list.error)} onRetry={() => void list.refetch()} />
      ) : list.data.length === 0 ? (
        <EmptyState
          title={t(filter === "active" ? "alerts.emptyActive" : "alerts.emptyAll")}
          mood={filter === "active" ? "success" : "idle"}
        >
          {filter === "active" && <p>{t("alerts.emptyActiveText")}</p>}
        </EmptyState>
      ) : (
        <AlertTable items={list.data} />
      )}
    </>
  );
}

/** Human description of an alert, from its kind and the fields its monitor recorded. */
export function useAlertText() {
  const { t, i18n } = useTranslation();
  return (a: Alert) => {
    // KIN-179: runners and tasks by name (the list names them); an id the server could not name stays as it is.
    const name = (id: string) => a.names?.[id] || id;
    const machine = a.details.machineId;
    const subject =
      a.kind === "storage_level" && machine && a.details.role ? `${name(machine)}/${a.details.role}` : name(a.subject);
    switch (a.kind) {
      case "runner_unreachable":
        return t("alerts.kind_runner_unreachable", { subject });
      case "storage_level":
        return t("alerts.kind_storage_level", { subject, usedPercent: a.details.usedPercent ?? "?" });
      case "egress_check_failed":
        return t("alerts.kind_egress_check_failed", { subject, code: codeLabel(t, "network.r_", a.details.code) });
      case "ci_failed":
        return t("alerts.kind_ci_failed", { subject, conclusion: codeLabel(t, "alerts.conclusion_", a.details.conclusion) });
      case "integration_circuit_open":
        return t("alerts.kind_integration_circuit_open", { subject });
      case "task_blocked":
        return t("alerts.kind_task_blocked", { subject, reason: lowerFirst(codeLabel(t, "tasks.block_", a.details.reason)) });
      case "runner_output_full":
        return t("alerts.kind_runner_output_full");
      case "cli_held":
        return t("alerts.kind_cli_held", {
          agent: a.details.agent ? agentLabel(t, a.details.agent) : "?",
          runnerId: a.details.runnerId ? name(a.details.runnerId) : "?",
          cause: t(`agents.cause_${a.details.cause ?? "rate_limit"}`, {
            defaultValue: a.details.cause ?? "?",
          }),
        });
      case "youtrack_write_failed":
        return t("alerts.kind_youtrack_write_failed", { subject, code: codeLabel(t, "tasks.publicationError_", a.details.code) });
      case "cli_usage_limit_hit":
      case "cli_usage_high":
        return t(`alerts.kind_${a.kind}`, {
          cli: a.details.cli ? agentLabel(t, a.details.cli) : "?",
          runnerId: a.details.runnerId ? name(a.details.runnerId) : "?",
          window: a.details.window ? windowLabel(t, a.details.window) : "?",
          usedPercent: a.details.usedPercent ?? "?",
          resetsAt: a.details.resetsAt ? new Date(a.details.resetsAt).toLocaleString(i18n.language) : "?",
        });
      case "owner_recovered":
        return t("alerts.kind_owner_recovered", { subject });
      case "ghrunner_suspended":
        return t("alerts.kind_ghrunner_suspended", { subject, reason: a.details.reason ?? "?" });
      case "ghrunner_problem":
        return t("alerts.kind_ghrunner_problem", {
          subject,
          reason: a.details.reason ? t(`ghRunners.reason_${a.details.reason}`, { defaultValue: a.details.reason }) : "?",
        });
      case "runner_terminal_opened":
        return t("alerts.kind_runner_terminal_opened", { subject, login: a.details.login ?? "?" });
      case "passkey_clone_suspected":
        return t("alerts.kind_passkey_clone_suspected", { subject, name: a.details.name ?? "?" });
      case "artifact_telegram_failed":
        return t("alerts.kind_artifact_telegram_failed", { subject, files: a.details.files ?? "?" });
      default:
        return t("alerts.kind_other", { kind: a.kind, subject });
    }
  };
}

/**
 * KIN-186: a code the server recorded (a block reason, a CI conclusion, an egress or YouTrack error) as its label; one
 * without a label reads as words ("project not found"), never as a raw code.
 */
export function codeLabel(t: TFunction, prefix: string, code: string | undefined): string {
  if (!code) return "?";
  const words = code.replaceAll("_", " ");
  // A server code is data: only a plain identifier may name a key (no "." or ":" reaching i18next's separators).
  if (!/^[a-z0-9_]+$/i.test(code)) return words;
  return t(`${prefix}${code}` as "alerts.title", { defaultValue: words });
}
const lowerFirst = (s: string) => s.charAt(0).toLocaleLowerCase() + s.slice(1);

const actions: AlertAction[] = ["acknowledge", "resolve", "dismiss"];
const severityRank: Record<AlertSeverity, number> = { info: 0, warning: 1, critical: 2 };

function AlertTable({ items }: { items: Alert[] }) {
  const { t } = useTranslation();
  const text = useAlertText();
  const act = useAlertAction();
  const notify = useNotify();
  const [error, setError] = useState<string>();
  const [analysis, setAnalysis] = useState<Alert>();
  const closeAnalysis = useCallback(() => setAnalysis(undefined), []);

  async function run(a: Alert, action: AlertAction) {
    setError(undefined);
    try {
      await act.mutateAsync({ id: a.id, action });
      notify(t(`alerts.done_${action}`));
    } catch (err) {
      setError(errorMessage(t, err));
    }
  }

  const columns: Column<Alert>[] = [
    {
      key: "severity",
      inList: "status",
      header: t("alerts.colSeverity"),
      render: (a) => <LevelBadge level={a.severity}>{t(`alerts.severity_${a.severity}`)}</LevelBadge>,
      sortValue: (a) => severityRank[a.severity],
    },
    {
      key: "alert",
      inList: "title",
      header: t("alerts.colAlert"),
      render: (a) => (
        <>
          <span>
            <NameText>{text(a)}</NameText>
          </span>
          {a.occurrences > 1 && <div className="muted">{t("alerts.occurrences", { count: a.occurrences })}</div>}
        </>
      ),
    },
    // KIN-182: beside the context panel (1440 px) and on a tablet the state and project columns drop out first.
    { key: "project", header: t("alerts.colProject"), render: (a) => a.projectName ?? t("alerts.platform"), hideBelow: 1000 },
    {
      key: "seen",
      inList: "facts",
      header: t("alerts.colSeen"),
      render: (a) => <RelativeTime iso={a.lastSeenAt} />,
      sortValue: (a) => a.lastSeenAt,
    },
    {
      key: "state",
      inList: "facts",
      header: t("alerts.colState"),
      render: (a) => <span className="badge">{t(`alerts.state_${a.state}`)}</span>,
      hideBelow: 900,
    },
    {
      key: "actions",
      inList: "actions",
      header: t("alerts.colActions"),
      // KIN-186: one visible action, the next step of the alert's lifecycle; the others in its "…" menu.
      render: (a) => {
        const all: { id: string; label: string; aria: string; run: () => void }[] = [
          ...(a.canManage ? actions.filter((x) => x !== "acknowledge" || a.state === "OPEN") : []).map((x) => ({
            id: x,
            label: t(`alerts.action_${x}`),
            aria: t(`alerts.action_${x}_label`, { alert: text(a) }),
            run: () => void run(a, x),
          })),
          ...((!a.analysisTask || a.analysisTask.failure) && a.canSuggestAnalysis
            ? [{ id: "analysis", label: t("alerts.action_analysis"), aria: t("alerts.action_analysis_label", { alert: text(a) }), run: () => setAnalysis(a) }]
            : []),
        ];
        const [main, ...more] = all;
        if (!main && !a.analysisTask) return <span className="muted">—</span>;
        return (
          <div className="actions">
            {a.analysisTask && <AnalysisStatus task={a.analysisTask} />}
            {main && (
              <div className="alert-actions">
                <Button variant="secondary" size="sm" disabled={act.isPending && main.id !== "analysis"} aria-label={main.aria} onClick={main.run}>
                  {main.label}
                </Button>
                {more.length > 0 && (
                  <Menu
                    label={t("alerts.moreActions_label", { alert: text(a) })}
                    items={more.map((m) => ({ id: m.id, label: m.label, onSelect: m.run, disabled: act.isPending && m.id !== "analysis" }))}
                  />
                )}
              </div>
            )}
          </div>
        );
      },
    },
  ];

  return (
    <>
      <FormAlert message={error} />
      <DataTable
        caption={t("alerts.title")}
        columns={columns}
        rows={items}
        rowKey={(a) => a.id}
        rowId={(a) => `alert-${a.id}`}
        listBelow={DENSE_LIST_BELOW}
      />
      {analysis && <AnalysisDialog alert={analysis} onClose={closeAnalysis} />}
    </>
  );
}

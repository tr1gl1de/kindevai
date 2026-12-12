import { useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { GHRunner, GHRunnerOp } from "../../api/types";
import { Badge } from "../../ui/Badge";
import { Button, buttonClass } from "../../ui/Button";
import { Section } from "../../ui/Card";
import { Name } from "../../ui/CliText";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { DataTable, DENSE_LIST_BELOW, type Column } from "../../ui/DataTable";
import { EmptyState, ErrorState, FormAlert, PageHeading } from "../../ui/feedback";
import { SelectField } from "../../ui/Field";
import { FilterBar } from "../../ui/FilterBar";
import { Intro } from "../../ui/Intro";
import { useNotify } from "../../ui/notify";
import { RelativeTime } from "../../ui/RelativeTime";
import { Toolbar } from "../../ui/Toolbar";
import { useUrlParams } from "../../ui/useUrlParams";
import { StepUpDialog } from "../identity/StepUpDialog";
import { stepUpRequired, type StepUpMethod } from "../identity/stepUp";
import { useRunners } from "../runners/queries";
import { useGHRunners, useGHRunnersBulk } from "./api";
import { ACTUAL_STATES, filterRunners, ONLINE_STATES, type Filters } from "./model";
import { desiredLabel, opErrorMessage, ReasonLabel, reasonTexts, ResourcesCell, StateBadge } from "./parts";
import "./ghRunners.css";

/** The server (ai-runner node) names by id, for runners that only carry the node id. */
export function useServerNames(): Map<string, string> {
  const nodes = useRunners();
  return useMemo(() => new Map((nodes.data ?? []).map((n) => [n.id, n.hostname])), [nodes.data]);
}

const FILTER_PARAMS = { node: "server", repo: "repo", state: "state" } as const;

/**
 * Owner-only (KIN-219, KIN-A-30 §14.3): every GitHub Actions runner with its desired and actual state, limits vs
 * usage, the reason of a pause and how it comes back; filters by server, repository and state (kept in the URL);
 * bulk start, stop, force-stop and remove with a confirmation (the last two need a step-up). KIN-220: "Deploy
 * runners" opens the wizard.
 */
export function GHRunnersPage() {
  const { t } = useTranslation();
  const runners = useGHRunners(15_000);
  const names = useServerNames();
  const [params, changeParams] = useUrlParams();
  const node = params.get("server") ?? "";
  const repo = params.get("repo") ?? "";
  const state = params.get("state") ?? "";
  const filters: Filters = { node, repo, state };
  const all = runners.data;
  const shown = useMemo(() => (all ? filterRunners(all, { node, repo, state }) : undefined), [all, node, repo, state]);
  const [selected, setSelected] = useState<Set<string>>(new Set());
  // Only runners still shown stay selected: a filter or a removal drops the rest.
  const picked = (shown ?? []).filter((r) => selected.has(r.id));

  const setFilter = (key: keyof Filters, value: string) => {
    setSelected(new Set()); // a selection hidden by a filter would come back unseen when it is cleared
    changeParams((p) => (value ? p.set(FILTER_PARAMS[key], value) : p.delete(FILTER_PARAMS[key])));
  };
  const toggle = (id: string) =>
    setSelected((s) => {
      const n = new Set(s);
      if (n.has(id)) n.delete(id);
      else n.add(id);
      return n;
    });

  const columns: Column<GHRunner>[] = [
    {
      key: "select",
      inList: "lead",
      header: t("ghRunners.colSelect"),
      hideHeader: true,
      className: "cell-select",
      render: (r) => (
        <label className="gh-check-target">
          <input
            type="checkbox"
            className="gh-check"
            checked={selected.has(r.id)}
            onChange={() => toggle(r.id)}
            aria-label={t("ghRunners.select", { name: r.name })}
          />
        </label>
      ),
    },
    {
      key: "name",
      header: t("ghRunners.colName"),
      // Not the ellipsis "cell-main": a runner name is kdv-<server>-<id>, the id is what tells runners apart.
      className: "gh-col-name",
      sortValue: (r) => r.name,
      render: (r) => <Link to={`/github-runners/${encodeURIComponent(r.id)}`}>{r.name}</Link>,
    },
    {
      key: "repo",
      inList: "facts",
      header: t("ghRunners.colRepo"),
      sortValue: (r) => r.repository,
      render: (r) => (
        <>
          <Name>{r.repository}</Name>
          {r.repositoryGone && <span className="muted gh-sub">{t("ghRunners.repoGone")}</span>}
        </>
      ),
    },
    {
      key: "server",
      header: t("ghRunners.colServer"),
      sortValue: (r) => names.get(r.nodeId) ?? r.nodeId,
      hideBelow: 900,
      render: (r) => <Name>{names.get(r.nodeId) ?? t("ghRunners.unknownServer")}</Name>,
    },
    {
      key: "state",
      inList: "status",
      header: t("ghRunners.colState"),
      sortValue: (r) => r.actual,
      render: (r) => (
        <>
          <StateBadge state={r.actual} />
          {/* A warning of the GitHub column, which a narrow table and a phone do not show. */}
          {r.registration === "lost" && <Badge tone="danger">{t("ghRunners.registration_lost")}</Badge>}
          {/* What the Control Plane wants is news only when the runner is not doing it. */}
          {(r.manualOff || r.desired !== "enabled" || !ONLINE_STATES.includes(r.actual)) && (
            <span className="muted gh-sub">{t("ghRunners.desiredVsActual", { desired: desiredLabel(t, r) })}</span>
          )}
          {r.operation && (
            <span className="gh-sub">{t("ghRunners.operationRunning", { op: t(`ghRunners.op_${r.operation.op}`, { defaultValue: r.operation.op }) })}</span>
          )}
        </>
      ),
    },
    { key: "reason", inList: "facts", header: t("ghRunners.colReason"), className: "gh-col-reason", render: (r) => <ReasonCell r={r} /> },
    { key: "resources", header: t("ghRunners.colResources"), render: (r) => <ResourcesCell r={r} />, hideBelow: 880 },
    { key: "priority", header: t("ghRunners.colPriority"), sortValue: (r) => r.priority, render: (r) => r.priority, hideBelow: 1100, className: "cell-nowrap" },
    {
      key: "labels",
      header: t("ghRunners.colLabels"),
      hideBelow: 1200,
      render: (r) =>
        r.labels.length ? (
          <ul className="gh-labels">
            {r.labels.map((l) => (
              <li key={l}>
                <code>{l}</code>
              </li>
            ))}
          </ul>
        ) : (
          <span className="muted">{t("ghRunners.noLabels")}</span>
        ),
    },
    {
      key: "github",
      header: t("ghRunners.colGitHub"),
      hideBelow: 1000,
      render: (r) => (
        <Badge tone={r.registration === "registered" ? "success" : r.registration === "lost" ? "danger" : "neutral"}>
          {t(`ghRunners.registration_${r.registration}`)}
        </Badge>
      ),
    },
    {
      key: "changed",
      header: t("ghRunners.colChanged"),
      hideBelow: 960,
      className: "cell-nowrap",
      sortValue: (r) => r.reportedAt ?? r.updatedAt,
      render: (r) => <RelativeTime iso={r.reportedAt ?? r.updatedAt} />,
    },
  ];

  const servers = useMemo(() => [...new Set((all ?? []).map((r) => r.nodeId))], [all]);
  const repos = useMemo(() => [...new Set((all ?? []).map((r) => r.repository))].sort(), [all]);
  const states = ACTUAL_STATES.filter((s) => (all ?? []).some((r) => r.actual === s) || s === filters.state);
  const filtered = filters.node || filters.repo || filters.state;
  const allShownPicked = !!shown && shown.length > 0 && picked.length === shown.length;

  return (
    <>
      <PageHeading>{t("ghRunners.title")}</PageHeading>
      <Intro text={t("ghRunners.intro")} more={t("ghRunners.introMore")} />
      <Section
        title={t("ghRunners.listTitle")}
        actions={
          <Link className={buttonClass(all && all.length === 0 ? "secondary" : "primary")} to="/github-runners/new">
            {t("ghRunners.deploy")}
          </Link>
        }
      >
        {all && all.length > 0 && (
          <>
            <FilterBar
              label={t("ghRunners.filters")}
              active={[node, repo, state].filter(Boolean).length}
              onClear={() => changeParams((p) => [...p.keys()].forEach((k) => p.delete(k)))}
            >
              <SelectField label={t("ghRunners.filterServer")} measure="short" value={filters.node} onChange={(e) => setFilter("node", e.target.value)}>
                <option value="">{t("ghRunners.all")}</option>
                {servers.map((id) => (
                  <option key={id} value={id}>
                    {names.get(id) ?? id}
                  </option>
                ))}
              </SelectField>
              <SelectField label={t("ghRunners.filterRepo")} measure="short" value={filters.repo} onChange={(e) => setFilter("repo", e.target.value)}>
                <option value="">{t("ghRunners.all")}</option>
                {repos.map((r) => (
                  <option key={r} value={r}>
                    {r}
                  </option>
                ))}
              </SelectField>
              <SelectField label={t("ghRunners.filterState")} measure="short" value={filters.state} onChange={(e) => setFilter("state", e.target.value)}>
                <option value="">{t("ghRunners.all")}</option>
                {states.map((s) => (
                  <option key={s} value={s}>
                    {t(`ghRunners.state_${s}`)}
                  </option>
                ))}
              </SelectField>
            </FilterBar>
            <div className="gh-listbar">
              <label className="gh-selectall">
                <input
                  type="checkbox"
                  className="gh-check"
                  checked={allShownPicked}
                  disabled={!shown?.length}
                  onChange={() => setSelected(allShownPicked ? new Set() : new Set((shown ?? []).map((r) => r.id)))}
                />
                {t("ghRunners.selectAll")}
              </label>
              <p className="muted" aria-live="polite">
                {t("ghRunners.shown", { count: shown?.length ?? 0, total: all.length })}
              </p>
            </div>
            <BulkBar picked={picked} onClear={() => setSelected(new Set())} onKeep={(ids) => setSelected(new Set(ids))} />
          </>
        )}
        <DataTable
          caption={t("ghRunners.listTitle")}
          columns={columns}
          rows={shown}
          rowKey={(r) => r.id}
          initialSort={{ key: "name", dir: "asc" }}
          listBelow={DENSE_LIST_BELOW}
          className="gh-table"
          error={runners.isError && <ErrorState message={t("ghRunners.loadFailed")} onRetry={() => void runners.refetch()} />}
          empty={
            filtered ? (
              <EmptyState title={t("ghRunners.noMatch")} mood="none" level={3} />
            ) : (
              <EmptyState title={t("ghRunners.empty")} level={3}>
                <p className="muted">{t("ghRunners.emptyHint")}</p>
                <Link className={buttonClass("primary")} to="/github-runners/new">
                  {t("ghRunners.deployFirst")}
                </Link>
              </EmptyState>
            )
          }
        />
      </Section>
    </>
  );
}

/** The reason label and, for a runner that is not running, a short line on what brings it back. */
function ReasonCell({ r }: { r: GHRunner }) {
  const { t, i18n } = useTranslation();
  const texts = reasonTexts(t, i18n.language, r.reason);
  if (!texts) return <span className="muted">—</span>;
  return (
    <>
      <span className="gh-reason">
        <ReasonLabel reason={r.reason} />
      </span>
      <span className="muted gh-sub">{texts.resume}</span>
    </>
  );
}

type BulkOp = Extract<GHRunnerOp, "start" | "stop" | "force-stop" | "remove">;
const BULK: { op: BulkOp; key: "Start" | "Stop" | "ForceStop" | "Remove"; danger?: boolean }[] = [
  { op: "start", key: "Start" },
  { op: "stop", key: "Stop" },
  { op: "force-stop", key: "ForceStop", danger: true },
  { op: "remove", key: "Remove", danger: true },
];

/**
 * Start, stop, force-stop or remove the selected runners, after a confirmation that names them; force-stop and remove
 * ask for a step-up first (403 step_up_required), then run once granted. Per-runner refusals are listed.
 */
function BulkBar({ picked, onClear, onKeep }: { picked: GHRunner[]; onClear: () => void; onKeep: (ids: string[]) => void }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const bulk = useGHRunnersBulk();
  const [confirm, setConfirm] = useState<BulkOp | null>(null);
  // The step-up keeps the runners it was asked for: the list may change while its dialog is open.
  const [stepUp, setStepUp] = useState<{ op: BulkOp; targets: GHRunner[]; scope: string; methods: StepUpMethod[] } | null>(null);
  const [failed, setFailed] = useState<{ id: string; text: string }[]>([]);
  const [error, setError] = useState<string>();
  const keyOf = (op: BulkOp) => BULK.find((b) => b.op === op)!.key;

  async function run(op: BulkOp, targets: GHRunner[] = picked) {
    if (bulk.isPending) return;
    setError(undefined);
    setFailed([]);
    try {
      const res = await bulk.mutateAsync({ ids: targets.map((r) => r.id), op });
      const byId = new Map(targets.map((r) => [r.id, r.name]));
      const bad = res.results.filter((x) => x.error);
      const ok = res.results.length - bad.length;
      setFailed(
        bad.map((x) => ({
          id: x.id,
          text: `${byId.get(x.id) ?? x.id}: ${t(`ghRunners.bulkError_${x.error}`, { defaultValue: t("ghRunners.bulkError_failed") })}`,
        })),
      );
      if (ok > 0) notify(t("ghRunners.bulkDone", { count: ok }));
      // Only the runners it could not reach stay selected, ready for another try.
      onKeep(bad.map((x) => x.id));
    } catch (e) {
      const su = stepUpRequired(e);
      if (su) setStepUp({ op, targets, ...su });
      else setError(opErrorMessage(t, e));
    } finally {
      setConfirm(null);
    }
  }

  return (
    <>
      <FormAlert message={error} />
      {failed.length > 0 && (
        <div className="warning gh-bulk-failed" role="alert">
          <p>{t("ghRunners.bulkFailed")}</p>
          <ul>
            {failed.map((f) => (
              <li key={f.id}>{f.text}</li>
            ))}
          </ul>
        </div>
      )}
      {picked.length > 0 && (
        <Toolbar label={t("ghRunners.bulkLabel")} className="gh-bulk">
          <span className="gh-bulk-count">{t("ghRunners.selected", { count: picked.length })}</span>
          {BULK.map((b) => (
            <Button key={b.op} size="sm" variant={b.danger ? "danger" : undefined} disabled={bulk.isPending} onClick={() => setConfirm(b.op)}>
              {t(`ghRunners.bulk${b.key}`)}
            </Button>
          ))}
          <Button size="sm" variant="ghost" onClick={onClear}>
            {t("ghRunners.clearSelection")}
          </Button>
        </Toolbar>
      )}
      {confirm && (
        <ConfirmDialog
          title={t(`ghRunners.bulk${keyOf(confirm)}Title`, { count: picked.length })}
          text={t(`ghRunners.bulk${keyOf(confirm)}Text`)}
          confirmLabel={t(`ghRunners.bulk${keyOf(confirm)}`)}
          cancelLabel={t("ghRunners.cancel")}
          tone={confirm === "start" ? "primary" : "danger"}
          busy={bulk.isPending}
          onConfirm={() => void run(confirm)}
          onCancel={() => setConfirm(null)}
        >
          <ul className="gh-confirm-list">
            {picked.map((r) => (
              <li key={r.id}>
                <Name>{r.name}</Name>
              </li>
            ))}
          </ul>
        </ConfirmDialog>
      )}
      {stepUp && (
        <StepUpDialog
          scope={stepUp.scope}
          action={t("ghRunners.bulkStepUpAction", { action: t(`ghRunners.bulk${keyOf(stepUp.op)}`), count: stepUp.targets.length })}
          methods={stepUp.methods}
          onCancel={() => setStepUp(null)}
          onGranted={() => {
            const { op, targets } = stepUp;
            setStepUp(null);
            void run(op, targets);
          }}
        />
      )}
    </>
  );
}

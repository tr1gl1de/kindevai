import { useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { GHRunner, GHRunnerOp } from "../../api/types";
import { Badge } from "../../ui/Badge";
import { Button, buttonClass } from "../../ui/Button";
import { Checkbox } from "../../ui/Choice";
import { Name } from "../../ui/CliText";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { DataTable, type Column } from "../../ui/DataTable";
import { DescriptionList } from "../../ui/DescriptionList";
import { EmptyState, ErrorState, FormAlert } from "../../ui/feedback";
import { SelectField } from "../../ui/Field";
import { FilterBar } from "../../ui/FilterBar";
import { Intro } from "../../ui/Intro";
import { numberFormat } from "../../ui/intl";
import { useNotify } from "../../ui/notify";
import { PageHeader } from "../../ui/PageHeader";
import { RelativeTime } from "../../ui/RelativeTime";
import { Toolbar } from "../../ui/Toolbar";
import { useUrlParams } from "../../ui/useUrlParams";
import { useFirstLoad } from "../../ui/useFirstLoad";
import { useIntegrations } from "../integrations/queries";
import { MissingRunnerRight } from "../integrations/RunnerRight";
import { useRunners } from "../runners/queries";
import { useGHRunners, useGHRunnersBulk } from "./api";
import { ACTUAL_STATES, filterRunners, ONLINE_STATES, type Filters } from "./model";
import { desiredLabel, opErrorMessage, ReasonLabel, reasonTexts, ResourcesCell, shownReason, StateBadge, appBlock, blockTexts } from "./parts";
import { useShownData } from "../../ui/errors";
import { closeWhenRefused, isRefused } from "../../ui/refusal";
import "./ghRunners.css";

/** The server (ai-runner node) names by id, for runners that only carry the node id. */
export function useServerNames(): Map<string, string> {
  const nodes = useRunners();
  return useMemo(() => new Map((nodes.data ?? []).map((n) => [n.id, n.hostname])), [nodes.data]);
}

/** Below this width (a tablet, the column beside the context panel) the rows are a list: the names keep their one line. */
const LIST_BELOW = 940;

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
  // The notice about the App's permission stands over the list: both show together.
  const waiting = useFirstLoad(runners, useIntegrations());
  const read = useShownData(runners);
  const all = waiting ? undefined : read;
  const failed = !all && runners.isError;
  const shown = useMemo(() => (all ? filterRunners(all, { node, repo, state }) : undefined), [all, node, repo, state]);
  const [selected, setSelected] = useState<Set<string>>(new Set());
  // Only runners still shown stay selected: a filter or a removal drops the rest.
  const picked = (shown ?? []).filter((r) => selected.has(r.id));
  closeWhenRefused(runners, selected.size > 0, () => setSelected(new Set()));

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
        <Checkbox className="gh-check-target" checked={selected.has(r.id)} onCheckedChange={() => toggle(r.id)}>
          <span className="visually-hidden">{t("ghRunners.select", { name: r.name })}</span>
        </Checkbox>
      ),
    },
    {
      key: "name",
      header: t("ghRunners.colName"),
      className: "gh-col-name",
      sortValue: (r) => r.name,
      render: (r) => <RunnerLink r={r} />,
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
      hideBelow: 1040,
      render: (r) => <Name>{names.get(r.nodeId) ?? t("ghRunners.unknownServer")}</Name>,
    },
    {
      key: "state",
      inList: "status",
      header: t("ghRunners.colState"),
      className: "gh-col-state",
      sortValue: (r) => r.actual,
      render: (r) => <StateCell r={r} />,
    },
    { key: "resources", header: t("ghRunners.colResources"), render: (r) => <ResourcesCell r={r} /> },
    { key: "priority", header: t("ghRunners.colPriority"), sortValue: (r) => r.priority, render: (r) => r.priority, hideBelow: 1240, className: "cell-nowrap" },
    {
      key: "changed",
      header: t("ghRunners.colChanged"),
      hideBelow: 1400,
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
      <PageHeader
        title={t("ghRunners.title")}
        action={
          <Link className={buttonClass(all && all.length === 0 ? "secondary" : "primary")} to="/github-runners/new">
            {t("ghRunners.deploy")}
          </Link>
        }
      />
      <Intro text={t("ghRunners.intro")} more={t("ghRunners.introMore")} />
      {!waiting && <MissingRunnerRight />}
      {/* A new list, not the moved skeleton: the notice above it came with it. */}
      <div key={waiting ? "loading" : "list"} className="gh-list">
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
              <Checkbox
                id="gh-select-all"
                checked={allShownPicked}
                disabled={!shown?.length}
                onCheckedChange={() => setSelected(allShownPicked ? new Set() : new Set((shown ?? []).map((r) => r.id)))}
              >
                {t("ghRunners.selectAll")}
              </Checkbox>
              <p className="muted" aria-live="polite">
                {t("ghRunners.shown", { count: shown?.length ?? 0, total: all.length })}
              </p>
            </div>
          </>
        )}
        <DataTable
          caption={t("ghRunners.listTitle")}
          columns={columns}
          rows={shown}
          rowKey={(r) => r.id}
          initialSort={{ key: "name", dir: "asc" }}
          listBelow={LIST_BELOW}
          details={{ label: t("ui.details"), name: (r) => r.name, render: (r) => <RunnerDetails r={r} />, withDropped: true }}
          className="gh-table"
          error={failed && <ErrorState message={t("ghRunners.loadFailed")} onRetry={() => void runners.refetch()} />}
          empty={
            filtered ? (
              <EmptyState title={t("ghRunners.noMatch")} mood="none" level={2} />
            ) : (
              <EmptyState title={t("ghRunners.empty")} level={2}>
                <p className="muted">{t("ghRunners.emptyHint")}</p>
                <Link className={buttonClass("primary")} to="/github-runners/new">
                  {t("ghRunners.deployFirst")}
                </Link>
              </EmptyState>
            )
          }
        />
        {!isRefused(runners) && <BulkBar picked={picked} onClear={() => setSelected(new Set())} onKeep={(ids) => setSelected(new Set(ids))} />}
      </div>
    </>
  );
}

/**
 * KIN-276: the runner's name on one line. It is kdv-<server>-<id>: what has no room is cut from the server's part, as the
 * id is what tells runners apart; the link keeps the whole name.
 */
function RunnerLink({ r }: { r: GHRunner }) {
  const at = r.name.lastIndexOf("-");
  return (
    <Link className="gh-name" to={`/github-runners/${encodeURIComponent(r.id)}`} title={r.name} aria-label={r.name}>
      {at > 0 && <span className="gh-name-head">{r.name.slice(0, at)}</span>}
      <span className="gh-name-id">{r.name.slice(Math.max(at, 0))}</span>
    </Link>
  );
}

/**
 * The state and, under it, what explains it: the running operation, the reason, or what is wanted instead. What to do about
 * a repository that became public is a matter of safety, so it is not left to the details.
 */
function StateCell({ r }: { r: GHRunner }) {
  const { t, i18n } = useTranslation();
  const blocked = blockTexts(t, r);
  const wanted = r.manualOff || r.desired !== "enabled" || !ONLINE_STATES.includes(r.actual);
  return (
    <>
      <StateBadge state={r.actual} />
      {/* KIN-619: a second state is marked, so the list's row makes room for it instead of cutting it. */}
      {r.registration === "lost" && (
        <span className="gh-second-state">
          <Badge tone="danger">{t("ghRunners.registration_lost")}</Badge>
        </span>
      )}
      {blocked && (
        <span className="gh-second-state">
          <Badge tone="warning">{blocked.badge}</Badge>
        </span>
      )}
      {r.operation && (
        <span className="gh-sub">{t("ghRunners.operationRunning", { op: t(`ghRunners.op_${r.operation.op}`, { defaultValue: r.operation.op }) })}</span>
      )}
      {shownReason(r) && (
        <span className="gh-sub">
          <ReasonLabel reason={shownReason(r)!} />
        </span>
      )}
      {r.reason === "public_repository" && <span className="muted gh-sub">{reasonTexts(t, i18n.language, r.reason)?.resume}</span>}
      {!r.operation && !r.reason && wanted && (
        <span className="muted gh-sub">{t("ghRunners.desiredVsActual", { desired: desiredLabel(t, r) })}</span>
      )}
    </>
  );
}

/** What a row has no room for: why the runner stands still and what brings it back, what is wanted, GitHub's side. */
function RunnerDetails({ r }: { r: GHRunner }) {
  const { t, i18n } = useTranslation();
  const texts = reasonTexts(t, i18n.language, shownReason(r));
  const blocked = blockTexts(t, r);
  return (
    <DescriptionList
      items={[
        ...(blocked
          ? [{ key: "blocked", label: t("ghRunners.howToResume"), value: blocked.resume }]
          : []),
        ...(texts
          ? [
              { key: "reason", label: t("ghRunners.colReason"), value: <ReasonLabel reason={r.reason} /> },
              { key: "resume", label: t("ghRunners.howToResume"), value: texts.resume },
            ]
          : []),
        { key: "wanted", label: t("ghRunners.colWanted"), value: desiredLabel(t, r) },
        ...(r.usage ? [{ key: "cpu", label: t("ghRunners.cpuUsageLabel"), value: t("ghRunners.cpuOfServer", { percent: numberFormat(i18n.language, { maximumFractionDigits: 1 }).format(r.usage.cpuPercent) }) }] : []),
        {
          key: "github",
          label: t("ghRunners.colGitHub"),
          value: (
            <Badge tone={r.registration === "registered" ? "success" : r.registration === "lost" ? "danger" : "neutral"}>
              {t(`ghRunners.registration_${r.registration}`)}
            </Badge>
          ),
        },
        {
          key: "labels",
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
            <span className="muted">{t("ghRunners.noLabels")}</span>
          ),
        },
      ]}
    />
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
 * The bar at the bottom edge while runners are selected (KIN-276): in reach from any row, and it moves none of them.
 * Start, stop, force-stop or remove the selected runners, after a confirmation that names them; force-stop and remove
 * ask for a step-up first (403 step_up_required), then run once granted. Per-runner refusals are listed.
 */
function BulkBar({ picked, onClear, onKeep }: { picked: GHRunner[]; onClear: () => void; onKeep: (ids: string[]) => void }) {
  const { t } = useTranslation();
  const notify = useNotify();
  const bulk = useGHRunnersBulk();
  const [confirm, setConfirm] = useState<BulkOp | null>(null);
  // The step-up keeps the runners it was asked for: the list may change while its dialog is open.
  const [failed, setFailed] = useState<{ id: string; text: string }[]>([]);
  const [error, setError] = useState<string>();
  // The pressed button goes away with the bar: the focus goes to "Select all", where the next selection starts.
  const leaving = useRef(false);
  const shown = picked.length > 0 || failed.length > 0 || !!error;
  useEffect(() => {
    if (shown || !leaving.current) return;
    leaving.current = false;
    // Without runners there is nothing to select: then the page's heading.
    const next = document.querySelector<HTMLElement>("#gh-select-all:enabled") ?? document.querySelector<HTMLElement>("h1");
    next?.focus({ preventScroll: true });
  }, [shown]);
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
      leaving.current = bad.length === 0;
      onKeep(bad.map((x) => x.id));
    } catch (e) {
      setError(opErrorMessage(t, e));
    } finally {
      setConfirm(null);
    }
  }

  const close = () => {
    setFailed([]);
    setError(undefined);
    leaving.current = true;
    onClear();
  };

  return (
    <>
      {shown && (
        <div className="gh-bulkbar">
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
          {picked.length > 0 ? (
            <Toolbar label={t("ghRunners.bulkLabel")} hideLegend className="gh-bulk">
              <span className="gh-bulk-count" aria-live="polite">
                {t("ghRunners.selected", { count: picked.length })}
              </span>
              <Button size="sm" variant="ghost" className="gh-bulk-clear" onClick={close}>
                {t("ghRunners.clearSelection")}
              </Button>
              {BULK.map((b) => (
                <Button key={b.op} size="sm" variant={b.danger ? "danger" : undefined} disabled={bulk.isPending} onClick={() => setConfirm(b.op)}>
                  {t(`ghRunners.bulk${b.key}`)}
                </Button>
              ))}
            </Toolbar>
          ) : (
            <Button size="sm" onClick={close}>
              {t("ghRunners.dismiss")}
            </Button>
          )}
        </div>
      )}
      {confirm && (
        <ConfirmDialog
          title={t(`ghRunners.bulk${keyOf(confirm)}Title`, { count: picked.length })}
          text={[
            t(`ghRunners.bulk${keyOf(confirm)}Text`),
            // KIN-619, KIN-621: GitHub refuses the removal of a registration while it blocks the App.
            ...(confirm === "remove" && picked.some(appBlock)
              ? [t(picked.some((r) => r.installationRefusal) ? "ghRunners.bulkRemoveRefusedNote" : "ghRunners.bulkRemoveSuspendedNote")]
              : []),
          ].join(" ")}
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
    </>
  );
}

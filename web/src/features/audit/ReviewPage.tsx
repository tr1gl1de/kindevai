import type { TFunction } from "i18next";
import { useId, useMemo, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { Link, useSearchParams } from "react-router";
import type { AuditEvent, Project, ReviewItem, ReviewRef, ReviewRevokeResult } from "../../api/types";
import { Badge } from "../../ui/Badge";
import { Button } from "../../ui/Button";
import { Card } from "../../ui/Card";
import { ConfirmDialog } from "../../ui/ConfirmDialog";
import { DataTable, type Column } from "../../ui/DataTable";
import { SelectField, TextField } from "../../ui/Field";
import { EmptyState, ErrorState, FormAlert, PageHeading } from "../../ui/feedback";
import { errorMessage, useShownData } from "../../ui/errors";
import { Intro } from "../../ui/Intro";
import { useLastShown } from "../../ui/lastShown";
import { NotApplied } from "../../ui/NotApplied";
import { closeWhenRefused } from "../../ui/refusal";
import { formatDateTime } from "../../ui/format";
import { useNotify } from "../../ui/notify";
import { Skeleton } from "../../ui/Skeleton";
import { useProjects } from "../projects/api";
import { EventDetails } from "./AuditPage";
import { actorLabel, kindLabel } from "./kinds";
import { useReviewRevoke, useSecurityReview } from "./reviewApi";
import "./audit.css";

const PRESETS = { "24h": 24, "7d": 24 * 7, "30d": 24 * 30 } as const;
type Preset = keyof typeof PRESETS;
type Window = Preset | "custom";

function isPreset(w: string | null): w is Preset {
  return w !== null && Object.hasOwn(PRESETS, w);
}

/** "YYYY-MM-DDTHH:mm" in the viewer's time zone, for datetime-local inputs. */
function localInput(d: Date): string {
  const p = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}T${p(d.getHours())}:${p(d.getMinutes())}`;
}

/**
 * KIN-199: after Owner recovery, the Owner reviews what was created since a chosen time (default: the last 7 days) —
 * accounts, invitations, runner enrollment tokens, runners and share links, with who created each — and revokes
 * them one by one or all at once (a step-up confirms "revoke all"). Other security changes are listed read-only.
 */
export function ReviewPage() {
  const { t, i18n } = useTranslation();
  const [params, setParams] = useSearchParams();
  const since = params.get("since") ?? undefined;
  const range: Window = params.get("window") === "custom" ? "custom" : isPreset(params.get("window")) ? (params.get("window") as Preset) : "7d";
  const review = useLastShown(useSecurityReview(since), "", since ?? "", true);
  const data = useShownData(review);
  const projects = useProjects();
  const revoke = useReviewRevoke();
  const notify = useNotify();
  const [confirm, setConfirm] = useState<ReviewRef[]>();
  const [error, setError] = useState<string>();

  const projectNames = useMemo(() => new Map((projects.data ?? []).map((p: Project) => [p.id, p.name])), [projects.data]);
  const items = data?.items ?? [];
  const active = items.filter((i) => i.state === "active");
  const lang = i18n.language;
  closeWhenRefused(review, confirm !== undefined, () => setConfirm(undefined));

  async function run(refs: ReviewRef[]) {
    setError(undefined);
    try {
      const { results } = await revoke.mutateAsync(refs);
      report(results);
    } catch (err) {
      setError(errorMessage(t, err));
    } finally {
      setConfirm(undefined);
    }
  }

  function report(results: ReviewRevokeResult[]) {
    const failed = results.filter((r) => r.status === "failed").length;
    const done = results.filter((r) => r.status === "revoked").length;
    if (failed > 0) setError(t("review.someFailed", { count: failed }));
    if (done > 0) notify(t("review.revokedCount", { count: done }));
  }

  const sign = useId();
  // Rows kept under a failed window may be out of date: nothing is revoked from them.
  const off = review.notApplied ? sign : undefined;
  const columns = useMemo(
    () => itemColumns(t, lang, projectNames, revoke.isPending, (it) => setConfirm([{ type: it.type, id: it.id }]), off),
    [t, lang, projectNames, revoke.isPending, off],
  );
  const changeColumns = useMemo(() => changeCols(t, lang), [t, lang]);
  const one = confirm?.length === 1 ? items.find((i) => i.type === confirm[0]!.type && i.id === confirm[0]!.id) : undefined;

  return (
    <>
      <PageHeading>
        {data ? t("review.title", { date: formatDateTime(data.since, lang) }) : t("review.titlePlain")}
      </PageHeading>
      <Intro text={t("review.intro")} more={t("review.introMore")} />
      <WindowForm
        range={range}
        since={since}
        onApply={(w, iso) => {
          const next = new URLSearchParams({ window: w });
          if (iso) next.set("since", iso);
          setParams(next);
        }}
      />
      <FormAlert message={error} />
      {review.isPending && <Skeleton variant="table" columns={5} rows={5} />}
      {review.isError && !data && <ErrorState message={errorMessage(t, review.error)} onRetry={() => void review.refetch()} />}
      <NotApplied q={review} id={sign} />
      {data && (
        <>
          <Card
            flat
            title={t("review.createdTitle")}
            className="page-section"
            actions={
              active.length > 1 && (
                <Button variant="danger" disabled={!!off} aria-describedby={off} loading={revoke.isPending} loadingText={t("form.submitting")} onClick={() => setConfirm(active.map(({ type, id }) => ({ type, id })))}>
                  {t("review.revokeAll", { count: active.length })}
                </Button>
              )
            }
          >
            {items.length === 0 ? (
              !off && <EmptyState title={t("review.emptyTitle")} mood="success" level={3}>
                <p>{t("review.empty")}</p>
              </EmptyState>
            ) : (
              <>
                <p className="muted">
                  {active.length > 0 ? t("review.activeCount", { count: active.length }) : t("review.noneActive")}
                </p>
                <DataTable caption={t("review.createdTitle")} columns={columns} rows={items} rowKey={(i) => `${i.type}:${i.id}`} />
              </>
            )}
          </Card>
          <Card flat title={t("review.changesTitle")} className="page-section">
            <p className="muted">
              {t("review.changesIntro")} <Link to="/audit">{t("review.openAudit")}</Link>
            </p>
            {data.changes.length === 0 ? (
              !off && <p>{t("review.noChanges")}</p>
            ) : (
              <DataTable caption={t("review.changesTitle")} columns={changeColumns} rows={data.changes} rowKey={(e) => String(e.id)} />
            )}
          </Card>
          {data.truncated && <p className="muted small">{t("review.truncated")}</p>}
        </>
      )}
      {confirm && (
        <ConfirmDialog
          title={one ? t("review.confirmOneTitle", { what: itemName(t, one) }) : t("review.confirmAllTitle", { count: confirm.length })}
          text={one ? t(`review.confirmOne_${one.type}`) : t("review.confirmAllText")}
          confirmLabel={one ? actionLabel(t, one) : t("review.revokeAll", { count: confirm.length })}
          cancelLabel={t("users.cancel")}
          busy={revoke.isPending}
          onConfirm={() => void run(confirm)}
          onCancel={() => setConfirm(undefined)}
        />
      )}
    </>
  );
}

function WindowForm({ range, since, onApply }: { range: Window; since?: string; onApply: (w: Window, since?: string) => void }) {
  const { t } = useTranslation();
  const [draft, setDraft] = useState<Window>(range);
  const [custom, setCustom] = useState(() => (range === "custom" && since ? localInput(new Date(since)) : ""));
  const [customError, setCustomError] = useState<string>();
  const [latest] = useState(() => localInput(new Date())); // the input's max: when the form opened

  function onSubmit(ev: FormEvent) {
    ev.preventDefault();
    if (draft !== "custom") {
      onApply(draft, new Date(Date.now() - PRESETS[draft] * 3600_000).toISOString());
      return;
    }
    const d = new Date(custom);
    if (!custom || Number.isNaN(d.getTime()) || d.getTime() > Date.now()) {
      setCustomError(t("review.customInvalid"));
      return;
    }
    onApply("custom", d.toISOString());
  }

  return (
    <form noValidate onSubmit={onSubmit} aria-label={t("review.windowLabel")} className="form-card filters">
      <FormAlert message={customError ? t("form.summary", { count: 1 }) : undefined} />
      <SelectField label={t("review.window")} value={draft} onChange={(e) => setDraft(e.target.value as Window)}>
        <option value="24h">{t("review.window_24h")}</option>
        <option value="7d">{t("review.window_7d")}</option>
        <option value="30d">{t("review.window_30d")}</option>
        <option value="custom">{t("review.window_custom")}</option>
      </SelectField>
      {draft === "custom" && (
        <TextField
          label={t("review.customSince")}
          hint={t("review.customHint")}
          type="datetime-local"
          value={custom}
          max={latest}
          error={customError}
          onChange={(e) => {
            setCustom(e.target.value);
            setCustomError(undefined);
          }}
        />
      )}
      <div className="form-actions">
        <Button type="submit">
          {t("review.apply")}
        </Button>
      </div>
    </form>
  );
}

type T = TFunction;

function itemName(t: T, it: ReviewItem): string {
  const what = t(`review.type_${it.type}`);
  if (it.type === "invitation") return `${what} (${t("review.role", { role: it.label })})`;
  return it.label ? `${what} ${it.label}` : `${what} ${it.id}`;
}

function actionLabel(t: T, it: ReviewItem): string {
  return it.type === "account" ? t("review.disable") : t("review.revoke");
}

function itemColumns(t: T, lang: string, projects: Map<string, string>, busy: boolean, onRevoke: (it: ReviewItem) => void, off?: string): Column<ReviewItem>[] {
  return [
    {
      key: "what",
      header: t("review.what"),
      render: (it) => (
        <>
          <strong>{t(`review.type_${it.type}`)}</strong>
          <br />
          {it.type === "invitation" ? t("review.role", { role: it.label }) : it.label}
          {it.projectId && <span className="muted"> · {projects.get(it.projectId) ?? t("audit.deletedProject")}</span>}{" "}
          <code className="muted">{it.id}</code>
        </>
      ),
    },
    {
      key: "created",
      inList: "facts",
      header: t("review.created"),
      sortValue: (it) => it.createdAt,
      render: (it) => <time dateTime={it.createdAt}>{formatDateTime(it.createdAt, lang)}</time>,
    },
    { key: "creator", inList: "facts", header: t("review.creator"), render: (it) => actorLabel(t, it.creator) },
    {
      key: "state",
      inList: "status",
      header: t("review.state"),
      render: (it) =>
        // A badge only for what needs a person; a settled state is a plain word (KIN-681).
        it.state === "active" ? <Badge tone="warning">{t("review.state_active")}</Badge> : <span className="muted">{t(`review.state_${it.state}`)}</span>,
    },
    {
      key: "action",
      header: t("review.action"),
      hideHeader: true,
      render: (it) =>
        it.state === "active" ? (
          <Button size="sm" variant="danger" disabled={busy || !!off} aria-describedby={off} onClick={() => onRevoke(it)} aria-label={`${actionLabel(t, it)}: ${itemName(t, it)}`}>
            {actionLabel(t, it)}
          </Button>
        ) : null,
    },
  ];
}

function changeCols(t: T, lang: string): Column<AuditEvent>[] {
  return [
    { key: "time", inList: "facts", header: t("audit.time"), render: (e) => <time dateTime={e.at}>{formatDateTime(e.at, lang)}</time> },
    { key: "actor", inList: "facts", header: t("audit.actor"), render: (e) => actorLabel(t, e.actor) },
    { key: "kind", inList: "title", header: t("audit.kind"), render: (e) => kindLabel(t, e.kind) },
    { key: "details", header: t("audit.details"), render: (e) => <EventDetails event={e} /> },
  ];
}

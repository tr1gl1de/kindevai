import type { TFunction } from "i18next";
import { useMemo, useRef, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { Link, useSearchParams } from "react-router";
import type { AuditEvent, AuditFilter, Project } from "../../api/types";
import { Button } from "../../ui/Button";
import { DataTable, DENSE_LIST_BELOW, type Column } from "../../ui/DataTable";
import { SelectField, TextField } from "../../ui/Field";
import { EmptyState, ErrorState, FormAlert, PageHeading } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { formatDateTime } from "../../ui/format";
import { useProjects } from "../projects/api";
import { useAuditEvents, useAuditKinds } from "./api";
import { actorLabel, kindLabel, reasonLabel, type AuditNames } from "./kinds";
import "./audit.css";
import { Skeleton } from "../../ui/Skeleton";

/** Filter fields as kept in the URL (dates as YYYY-MM-DD in the viewer's time zone). */
interface Draft {
  actor: string;
  project: string;
  kind: string;
  from: string;
  to: string;
}

const FIELDS = ["actor", "project", "kind", "from", "to"] as const;

function readDraft(params: URLSearchParams): Draft {
  const d = { actor: "", project: "", kind: "", from: "", to: "" };
  for (const f of FIELDS) d[f] = params.get(f) ?? "";
  return d;
}

const DATE_RE = /^\d{4}-\d{2}-\d{2}$/;

/** Start of the local day as RFC 3339; `nextDay` gives the exclusive end of an inclusive "to" date. */
function dayStart(date: string, nextDay = false): string | undefined {
  if (!DATE_RE.test(date)) return undefined;
  const [y, m, d] = date.split("-").map(Number) as [number, number, number];
  const t = new Date(y, m - 1, d + (nextDay ? 1 : 0));
  return Number.isNaN(t.getTime()) ? undefined : t.toISOString();
}

function toFilter(d: Draft): AuditFilter {
  return {
    actor: d.actor.trim() || undefined,
    project: d.project || undefined,
    kind: d.kind || undefined,
    from: dayStart(d.from),
    to: dayStart(d.to, true),
  };
}

/** Owner-only, read-only view of the append-only audit log with filters and "load more" pagination. */
export function AuditPage() {
  const { t, i18n } = useTranslation();
  const [params, setParams] = useSearchParams();
  const applied = useMemo(() => readDraft(params), [params]);
  const filter = useMemo(() => toFilter(applied), [applied]);
  const events = useAuditEvents(filter);
  const projects = useProjects();
  const filtered = FIELDS.some((f) => applied[f] !== "");

  const projectNames = useMemo(() => new Map((projects.data ?? []).map((p) => [p.id, p.name])), [projects.data]);
  const rows = events.data?.pages.flatMap((p) => p.events) ?? [];
  // KIN-204: each page names its own runners, tasks and approvals; together they name every loaded row.
  const names = useMemo(
    () => Object.assign({}, ...(events.data?.pages ?? []).map((p) => p.names ?? {})) as AuditNames,
    [events.data?.pages],
  );
  const columns = useMemo(() => eventColumns(t, i18n.language, projectNames, names), [t, i18n.language, projectNames, names]);

  return (
    <>
      <PageHeading>{t("audit.title")}</PageHeading>
      <p className="muted">
        {t("audit.intro")} <Link to="/audit/review">{t("audit.reviewLink")}</Link>
      </p>
      <Filters
        initial={applied}
        projects={projects.data ?? []}
        onApply={(d) => {
          const next = new URLSearchParams();
          for (const f of FIELDS) if (d[f].trim()) next.set(f, d[f].trim());
          setParams(next);
        }}
        onReset={filtered ? () => setParams(new URLSearchParams()) : undefined}
      />
      {events.isPending && <Skeleton variant="table" columns={4} rows={8} />}
      {events.isError && <ErrorState message={errorMessage(t, events.error)} onRetry={() => void events.refetch()} />}
      {events.isSuccess && rows.length === 0 && (
        <EmptyState title={t("audit.emptyTitle")}>
          <p>{filtered ? t("audit.empty") : t("audit.emptyAll")}</p>
        </EmptyState>
      )}
      {rows.length > 0 && (
        <>
          <DataTable
            caption={t("audit.title")}
            className="audit-log"
            columns={columns}
            rows={rows}
            rowKey={(e) => String(e.id)}
            listBelow={DENSE_LIST_BELOW}
            details={{
              label: t("audit.details"),
              name: (e) => kindLabel(t, e.kind),
              render: (e) => <EventDetails event={e} names={names} showKind />,
            }}
          />
          <div className="list-footer">
            <p className="muted">
              {t("audit.shown", { count: rows.length })}
            </p>
            {events.hasNextPage && (
              <Button loading={events.isFetchingNextPage} loadingText={t("audit.loadingMore")} onClick={() => void events.fetchNextPage()}>
                {t("audit.loadMore")}
              </Button>
            )}
          </div>
          {events.isFetchNextPageError && <ErrorState message={errorMessage(t, events.error)} onRetry={() => void events.fetchNextPage()} />}
        </>
      )}
    </>
  );
}

function Filters({
  initial,
  projects,
  onApply,
  onReset,
}: {
  initial: Draft;
  projects: Project[];
  onApply: (d: Draft) => void;
  onReset?: () => void;
}) {
  const { t } = useTranslation();
  const kinds = useAuditKinds();
  const [draft, setDraft] = useState(initial);
  const [toError, setToError] = useState<string>();
  // The URL is the applied filter: Back/Forward, a shared link or the nav link replace what the form shows.
  const [shown, setShown] = useState(initial);
  if (shown !== initial) {
    setShown(initial);
    setDraft(initial);
    setToError(undefined);
  }
  const toRef = useRef<HTMLInputElement>(null);
  const set = (f: keyof Draft) => (e: { target: { value: string } }) => {
    setDraft((d) => ({ ...d, [f]: e.target.value }));
    if (f === "from" || f === "to") setToError(undefined);
  };

  function onSubmit(ev: FormEvent) {
    ev.preventDefault();
    if (draft.from && draft.to && draft.to < draft.from) {
      setToError(t("audit.toBeforeFrom"));
      toRef.current?.focus();
      return;
    }
    onApply(draft);
  }

  // A kind from the URL that is not (yet) in the list stays selectable.
  const kindOptions = [...new Set([...(kinds.data ?? []), ...(draft.kind ? [draft.kind] : [])])].sort();
  return (
    <form noValidate onSubmit={onSubmit} aria-label={t("audit.filters")} className="card form-card filters">
      <FormAlert message={toError ? t("form.summary", { count: 1 }) : undefined} />
      <TextField
        label={t("audit.actor")}
        hint={t("audit.actorHint")}
        autoCapitalize="none"
        autoComplete="off"
        spellCheck={false}
        value={draft.actor}
        onChange={set("actor")}
      />
      <SelectField label={t("audit.project")} value={draft.project} onChange={set("project")}>
        <option value="">{t("audit.allProjects")}</option>
        {projects.map((p) => (
          <option key={p.id} value={p.id}>
            {p.name}
          </option>
        ))}
      </SelectField>
      <SelectField label={t("audit.kind")} value={draft.kind} onChange={set("kind")}>
        <option value="">{t("audit.allKinds")}</option>
        {kindOptions.map((k) => (
          <option key={k} value={k}>
            {kindLabel(t, k)}
          </option>
        ))}
      </SelectField>
      <TextField label={t("audit.from")} type="date" value={draft.from} max={draft.to || undefined} onChange={set("from")} />
      <TextField ref={toRef} label={t("audit.to")} type="date" value={draft.to} min={draft.from || undefined} error={toError} onChange={set("to")} />
      <div className="form-actions">
        <Button type="submit" variant="primary">
          {t("audit.apply")}
        </Button>
        {onReset && (
          <Button variant="ghost" onClick={onReset}>
            {t("audit.reset")}
          </Button>
        )}
      </div>
    </form>
  );
}

type T = TFunction;

/**
 * The log's columns: when, what, who and where; the recorded facts open under the row (KIN-268), so the log fits its
 * column without sideways scrolling. On phones each event is a card (DataTable, KIN-163).
 */
function eventColumns(t: T, lang: string, projectNames: Map<string, string>, names: AuditNames): Column<AuditEvent>[] {
  return [
    { key: "time", inList: "facts", header: t("audit.time"), className: "cell-nowrap", render: (e) => <time dateTime={e.at}>{formatDateTime(e.at, lang)}</time> },
    {
      key: "kind",
      inList: "title",
      header: t("audit.kind"),
      render: (e) => (
        <>
          {kindLabel(t, e.kind)}
          <NamedSubject event={e} names={names} />
        </>
      ),
    },
    {
      key: "actor",
      inList: "facts",
      header: t("audit.actor"),
      // A runner by name; its ID stays on hover (KIN-204).
      render: (e) => (e.actor.type === "runner" ? <span title={e.actor.id}>{actorLabel(t, e.actor, names)}</span> : actorLabel(t, e.actor)),
    },
    {
      key: "project",
      header: t("audit.project"),
      className: "cell-clip",
      hideBelow: 640,
      render: (e) => (e.projectId ? (projectNames.get(e.projectId) ?? t("audit.deletedProject")) : t("audit.platform")),
    },
  ];
}

/** Detail keys that hold the id of a nameable object (KIN-204). */
const REF_KEYS: Record<string, RefType> = { runnerId: "runner", taskId: "task", approvalId: "approval" };
type RefType = "runner" | "task" | "approval";
const REF_PATH: Record<RefType, string> = { runner: "/runners/", task: "/tasks/", approval: "/approvals/" };
/** Detail keys with a translated name; others show as recorded. */
const DETAIL_KEYS = new Set(["reason", "runnerId", "taskId", "approvalId"]);

/** A runner, task or approval by its name with a link (the reference on hover); unnamed, the reference as recorded. */
function Ref({ type, id, names, raw }: { type: RefType; id: string; names: AuditNames; raw: string }) {
  const { t } = useTranslation();
  const name = names[`${type}:${id}`];
  if (!name) return <code>{raw}</code>;
  return (
    <Link to={REF_PATH[type] + encodeURIComponent(id)} title={raw}>
      {type === "approval" ? t("audit.ref_approval", { title: name }) : name}
    </Link>
  );
}

/** A card's human key (PAY-5); some events carry the card's internal id instead, which only the details show. */
const CARD_KEY = /^[A-Z][A-Z0-9]*-\d+$/;

/**
 * The card, or the runner, task or approval whose name the page knows, that an event is about: the log names it without
 * opening the row (KIN-268).
 */
function NamedSubject({ event: e, names }: { event: AuditEvent; names: AuditNames }) {
  const [type, id] = e.subject?.split(/:(.*)/s) ?? [];
  if (type === "issue" && id && CARD_KEY.test(id)) {
    return (
      <span className="audit-subject">
        {e.kind === "tracker.issue_deleted" ? id : <Link to={`/issues/${id}`}>{id}</Link>}
        {e.details?.title && <span className="muted">{e.details.title}</span>}
      </span>
    );
  }
  if (!e.subject || !type || !id || !(type in REF_PATH) || !names[`${type}:${id}`]) return null;
  return (
    <span className="audit-subject">
      <Ref type={type as RefType} id={id} names={names} raw={e.subject} />
    </span>
  );
}

/** What was recorded: the subject, the details and, with showKind, the event's code as the API names it. */
export function EventDetails({ event: e, names = {}, showKind = false }: { event: AuditEvent; names?: AuditNames; showKind?: boolean }) {
  const { t } = useTranslation();
  const raw = e.details ?? {};
  // reasonCode only selects the translated reason; it is not a line of its own.
  const details = Object.entries(raw).filter(([k]) => k !== "reasonCode").sort(([a], [b]) => a.localeCompare(b));
  const [subjectType, subjectId] = e.subject?.split(/:(.*)/s) ?? [];
  return (
    <>
      {e.subject &&
        (subjectType && subjectId && subjectType in REF_PATH ? (
          <Ref type={subjectType as RefType} id={subjectId} names={names} raw={e.subject} />
        ) : (
          <code>{e.subject}</code>
        ))}
      {(details.length > 0 || showKind) && (
        <dl className="audit-details">
          {showKind && (
            <div>
              <dt>{t("audit.kindCode")}</dt>
              <dd>
                <code>{e.kind}</code>
              </dd>
            </div>
          )}
          {details.map(([k, v]) => (
            <div key={k}>
              <dt>{DETAIL_KEYS.has(k) ? t(`audit.detail_${k}` as "audit.detail_reason") : k}</dt>
              <dd>
                {REF_KEYS[k] ? <Ref type={REF_KEYS[k]} id={v} names={names} raw={v} /> : k === "reason" ? reasonLabel(t, e.kind, raw) : v}
              </dd>
            </div>
          ))}
        </dl>
      )}
    </>
  );
}

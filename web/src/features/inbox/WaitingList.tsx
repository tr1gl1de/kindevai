import { useCallback, useId, useRef, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { Alert, Approval, Blocker } from "../../api/types";
import { LevelBadge, type Tone } from "../../ui/Badge";
import { buttonClass } from "../../ui/Button";
import { Disclosure } from "../../ui/Disclosure";
import { Icon, type IconNode } from "../../ui/Icon";
import { blockedIcon, decisionsIcon, errorIcon } from "../../ui/icons";
import { NameText } from "../../ui/CliText";
import { FormAlert } from "../../ui/feedback";
import { useListMotion } from "../../ui/motion/useListMotion";
import { RelativeTime } from "../../ui/RelativeTime";
import { AlertActions, useAlertActions } from "../alerts/AlertActions";
import { codeLabel, useAlertText } from "../alerts/alertText";
import { useHighlightNew } from "../../ui/useHighlightNew";
import { RiskBadge } from "../approvals/badges";
import { blockerAction, blockerTodo } from "../blockers/BlockerItem";
import { alertOf, alertTask, type WaitingEntry, type WaitingItem } from "./waiting";
import "./inbox.css";

type AlertTools = ReturnType<typeof useAlertActions>;

const itemId = (key: string) => `waiting-${key}`;

/**
 * Tasks with everything that waits in them (KIN-274). An alert is dealt with here; a decision is not: each request links
 * to its own page, which shows exactly what is approved. `owner` only chooses the words, the server checks the role.
 */
export function WaitingList({ items, owner, level = 2, explained }: {
  items: WaitingItem[];
  owner: boolean;
  level?: 2 | 3;
  /** What stands above the list already says why nothing here can be decided yet: no row repeats it (KIN-486). */
  explained?: boolean;
}) {
  const motion = useListMotion();
  const list = useRef<HTMLElement | null>(null);
  const { ref } = motion;
  const both = useCallback((el: HTMLElement | null) => {
    list.current = el;
    ref(el);
  }, [ref]);
  useHighlightNew(list, items.map((i) => i.key)); // what came while the page was open (KIN-341)
  const tools = useAlertActions((a, request) => {
    motion.expectChange(request);
    const index = items.findIndex((i) => i.entries.some((e) => alertOf(e)?.id === a.id));
    // Looked up when the answer is there: a refused change puts the alert back as a new element.
    const keys = [items[index], items[index + 1], items[index - 1]].flatMap((i) => (i ? [i.key] : []));
    const settle = () => {
      // The button went away with the alert: the focus goes on to what is next, not to the top of the document.
      if (document.activeElement && document.activeElement !== document.body) return;
      const place = keys.map((key) => document.getElementById(itemId(key))).find(Boolean);
      (place ?? document.querySelector<HTMLElement>("h1"))?.focus();
    };
    request.then(settle, settle);
  });
  return (
    <>
      <ul className="card-list card-rows inbox-list arrivals" ref={both}>
        {items.map((item) => (
          <Item key={item.key} item={item} owner={owner} level={level} tools={tools} explained={explained} />
        ))}
      </ul>
      {tools.dialog}
    </>
  );
}

/** What the entries say of their task: an approval and a blocker name it, an alert may. */
export function taskOf({ entries }: WaitingItem) {
  for (const e of entries) {
    if (e.type === "approval") return { title: e.approval.taskTitle, project: e.approval.projectName, href: `/tasks/${encodeURIComponent(e.approval.taskId)}` };
    if (e.type === "blocker") {
      const b = e.blocker;
      const href = b.taskId ? `/tasks/${encodeURIComponent(b.taskId)}` : b.issue && `/issues/${encodeURIComponent(b.issue.key)}`;
      return { title: b.title, project: b.projectName, href };
    }
    const task = alertTask(e.alert);
    const title = task && e.alert.names?.[task];
    if (title) return { title, project: e.alert.projectName, href: `/tasks/${encodeURIComponent(task)}` };
  }
  return undefined;
}

function Item({ item, owner, level, tools, explained }: { item: WaitingItem; owner: boolean; level: 2 | 3; tools: AlertTools; explained?: boolean }) {
  const { t } = useTranslation();
  const id = useId();
  const text = useAlertText();
  const Heading = `h${level}` as const;
  const task = taskOf(item);
  // A failure of no task is its own title.
  const lone = item.entries.find((e) => e.type === "alert")?.alert;
  const project = (task ? task.project : lone?.projectName) ?? t("alerts.platform");
  // The card's key, which messages and the tracker name it by (KIN-340).
  const key = item.entries.map((e) => (e.type === "blocker" ? e.blocker.issue?.key : undefined)).find(Boolean);
  return (
    <li id={itemId(item.key)} tabIndex={-1} className="card inbox-item">
      <article className="item" aria-labelledby={id}>
        <div className="row inbox-name">
          <Heading id={id} className="inbox-title touch-links">
            {task ? task.href ? <Link to={task.href}>{task.title}</Link> : task.title : lone && <NameText>{text(lone)}</NameText>}
          </Heading>
          {key && <span className="mono muted small">{key}</span>}
        </div>
        <ul className="inbox-entries">
          {item.entries.map((e, n) => (
            <li key={`${e.type}:${e.id}`} className="inbox-entry">
              {/* The project is told once per item, on its first line. */}
              <Entry e={e} title={task?.title} project={n === 0 ? project : undefined} owner={owner} tools={tools} explained={explained} />
            </li>
          ))}
        </ul>
      </article>
    </li>
  );
}

function Entry({ e, title, project, owner, tools, explained }: {
  e: WaitingEntry; title?: string; project?: string; owner: boolean; tools: AlertTools; explained?: boolean;
}) {
  const { t } = useTranslation();
  const text = useAlertText();
  if (e.type === "alert") return <Failure a={e.alert} titled={title !== undefined} project={project} tools={tools} />;
  // KIN-628: the alert about the same stop keeps its button and what it counted, under the text of what it joined.
  const a = e.joined;
  const joined: Joined | undefined = a && {
    // Folded: both kinds it stands for, then how often it happened.
    facts: [
      `${t(e.type === "approval" ? "inbox.kind_approval" : "inbox.kind_blocker")} · ${t("inbox.kind_alert")}`,
      ...(a.occurrences > 1 ? [t("alerts.occurrences", { count: a.occurrences })] : []),
    ],
    // The quieter button: the other one solves it.
    action: <AlertActions alert={a} text={text(a)} variant="ghost" {...tools} />,
    error: tools.error?.id === a.id ? tools.error.message : undefined,
  };
  if (e.type === "approval") return <Decision a={e.approval} title={title} project={project} ready={e.ready} owner={owner} explained={explained} joined={joined} />;
  return <Blocked b={e.blocker} project={project} joined={joined} />;
}

/** What a joined alert adds to the row it joined. */
interface Joined {
  facts: ReactNode[];
  action: ReactNode;
  error?: string;
}

function Decision({ a, title, project, ready, owner, explained, joined }: {
  a: Approval; title?: string; project?: string; ready: boolean; owner: boolean; explained?: boolean; joined?: Joined;
}) {
  const { t } = useTranslation();
  const request = t(`approvals.scope_${a.scope}`);
  const decide = ready && owner;
  const note = [
    !ready && !explained && t("inbox.afterVerification"),
    ready && a.reason === "scope_exceeded" && t("approvals.reason_scope_exceeded"),
    a.startedByMember && t("approvals.startedByMember", { member: a.startedByMember }),
  ].filter(Boolean).join(" ");
  return (
    <Row
      icon={decisionsIcon}
      tone={ready ? "info" : undefined}
      what={<strong>{request}</strong>}
      // A card may have had several tasks: a request never stands under the name of another one.
      other={a.taskTitle !== title ? a.taskTitle : undefined}
      note={note || undefined}
      joined={joined}
      facts={[project, <RelativeTime key="at" iso={a.requestedAt} />]}
      more={[t("inbox.revision", { number: a.planRevision }), <RiskBadge key="risk" risk={a.risk} />]}
      action={
        <Link to={`/approvals/${encodeURIComponent(a.id)}`} className={buttonClass(decide ? "secondary" : "ghost")}>
          {t(decide ? "blockers.decide" : "inbox.open")} <span className="visually-hidden">{t("inbox.requestOf", { request, title: a.taskTitle })}</span>
        </Link>
      }
    />
  );
}

function Blocked({ b, project, joined }: { b: Blocker; project?: string; joined?: Joined }) {
  const { t } = useTranslation();
  return (
    <Row
      icon={blockedIcon}
      tone="warning"
      what={<strong>{t(`blockers.kind_${b.kind}`)}</strong>}
      note={blockerTodo(t, b)}
      joined={joined}
      facts={[project, <RelativeTime key="at" iso={b.since} />]}
      more={[b.impact > 1 && `${t("blockers.holdsUp")}: ${t("blockers.impact", { count: b.impact })}`]}
      action={
        <Link to={b.where.href} className={buttonClass("secondary")}>
          {blockerAction(t, b)} <span className="visually-hidden">{t("blockers.openFor", { title: b.title })}</span>
        </Link>
      }
    />
  );
}

const SEVERITY_TONE = { info: "info", warning: "warning", critical: "danger" } as const;

function Failure({ a, titled, project, tools }: { a: Alert; titled: boolean; project?: string; tools: AlertTools }) {
  const { t } = useTranslation();
  const text = useAlertText()(a);
  // Under its task the alert need not name the task again.
  const short = a.kind === "task_blocked" ? codeLabel(t, "tasks.block_", a.details.reason) : text;
  return (
    <>
      <Row
        icon={errorIcon}
        tone={SEVERITY_TONE[a.severity]}
        what={
          <>
            {titled && <strong><NameText>{short}</NameText></strong>} <Severity a={a} />
          </>
        }
        facts={[project, <RelativeTime key="at" iso={a.lastSeenAt} />]}
        more={[a.occurrences > 1 && t("alerts.occurrences", { count: a.occurrences })]}
        action={<AlertActions alert={a} text={text} {...tools} />}
      />
      {tools.error?.id === a.id && <FormAlert message={tools.error.message} />}
    </>
  );
}

function Severity({ a }: { a: Alert }) {
  const { t } = useTranslation();
  return <LevelBadge level={a.severity}>{t(`alerts.severity_${a.severity}`)}</LevelBadge>;
}

/** One thing that waits: a line of what it is, where and since when, at most one line of what to do, the way to deal with
 * it, and the rest of its facts folded (KIN-680: at most three in sight). */
function Row({ icon, tone, what, other, note, facts, more = [], action, joined }: {
  /** The kind of thing, as on its tab (InboxLayout). */
  icon: IconNode;
  tone?: Exclude<Tone, "neutral">;
  what: ReactNode;
  /** The task it is of, where that is not the one of the title. */
  other?: string;
  note?: string;
  /** The empty ones leave no dot behind. */
  facts: ReactNode[];
  more?: ReactNode[];
  action: ReactNode;
  joined?: Joined;
}) {
  const { t } = useTranslation();
  const dotted = (list: ReactNode[]) => list.filter(Boolean).map((f, i) => (
    // oxlint-disable-next-line react/no-array-index-key -- a fixed order of facts
    <span key={i}>{f}</span>
  ));
  const folded = dotted([...(joined?.facts ?? []), ...more]);
  return (
    <>
      <div className="inbox-row">
        <div className="inbox-icon"><Icon of={icon} tone={tone} className="inbox-tone" size={16} /></div>
        <div className="item">
          <div className="meta-line inbox-meta muted">
            <span className="inbox-what">{what}</span>
            {dotted(facts)}
          </div>
          {other && <p className="inbox-note">{other}</p>}
          {note && <p className="inbox-note">{note}</p>}
          {folded.length > 0 && (
            <Disclosure title={t("ui.details")}>
              <p className="meta-line muted">{folded}</p>
            </Disclosure>
          )}
        </div>
        <div className={joined ? "inbox-action actions" : "inbox-action"}>
          {action}
          {joined?.action}
        </div>
      </div>
      {joined?.error && <FormAlert message={joined.error} />}
    </>
  );
}

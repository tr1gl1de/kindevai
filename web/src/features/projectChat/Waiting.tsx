import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import type { Blocker } from "../../api/types";
import { buttonClass } from "../../ui/Button";
import { DecisionShell } from "../../ui/DecisionCard";
import { ErrorState } from "../../ui/feedback";
import type { ChatMessage } from "../../ui/MessageList";
import { Skeleton } from "../../ui/Skeleton";
import { useShownData } from "../../ui/errors";
import { Decision } from "../decisions/AgentDecisions";
import { useTaskDecisions } from "../decisions/api";
import { useMyBlockers } from "../inbox/useWaiting";
import { usePaused } from "../thinking/paused";
import type { ChatScope } from "./api";
import { ProjectName } from "./ProjectName";
import { TaskLink } from "./TaskLink";
import { clip } from "./text";

const POLL_MS = 15_000;

/** Only a page of the panel itself: never `//host` or an address with a scheme. */
const inPanel = (href: string) => /^\/(?![/\\])/.test(href);

/**
 * KIN-656: what waits for the person, at the end of the chat, in the chat's scope: each task's agent questions, answered
 * in place, and each merge into dev, which leads to the existing review (the chat never merges). Read from the platform's
 * own blockers, so it needs no runner and no word from the model. A task that asked stays while the chat is open, so the
 * card answered under the reader does not vanish with the focus in it.
 */
export function useWaitingLines(projectId: ChatScope, userId: string, enabled: boolean,
  /** The chat over all projects: the ones it covers, by id; what waits elsewhere is not its business (KIN-657). */
  projects?: ReadonlyMap<string, string>) {
  const { t } = useTranslation();
  const paused = usePaused(); // off screen: read again when it is back, not meanwhile
  const q = useMyBlockers(paused ? 0 : POLL_MS);
  const data = useShownData(q);
  const mine = (data?.blockers ?? []).filter((b) => b.actionable && b.taskId && (projectId === null ? !!projects?.has(b.projectId) : b.projectId === projectId));
  const asking = mine.filter((b) => b.kind === "decision");
  const [asked, setAsked] = useState<ReadonlyMap<string, Blocker>>(() => new Map());
  const fresh = asking.filter((b) => !asked.has(b.taskId!));
  if (fresh.length > 0) setAsked(new Map([...asked, ...fresh.map((b) => [b.taskId!, b] as const)]));
  if (!enabled) return { first: q, lines: [] };
  const line = (id: string, say: string, body: ChatMessage["body"]): ChatMessage => ({ id, author: "notice", text: "", say, body, tail: true });
  const of = (b: Blocker) => projectId === null && <ProjectName id={b.projectId} name={projects?.get(b.projectId) ?? b.projectName} />;
  const lines = [
    ...[...asked].map(([taskId, b]) => line(`ask-${taskId}`, t("projectChat.waits.question", { title: clip(b.title, 100) }),
      <>{of(b)}<Questions blocker={b} userId={userId} live={asking.some((x) => x.taskId === taskId)} /></>)),
    ...mine.filter((b) => b.kind === "approval_merge").map((b) => line(`merge-${b.id}`, t("projectChat.waits.merge"), <>{of(b)}<Merge blocker={b} /></>)),
  ];
  if (q.isError && data === undefined) {
    lines.push(line("waits-failed", "", <ErrorState message={t("projectChat.waits.failed")} onRetry={() => void q.refetch()} />));
  }
  return { first: q, lines };
}

function Questions({ blocker: b, userId, live }: { blocker: Blocker; userId: string; live: boolean }) {
  const { t } = useTranslation();
  const taskId = b.taskId!;
  const q = useTaskDecisions(taskId, live);
  const list = q.data?.decisions ?? [];
  // Open ones, and those that were open while the chat stood: they close under the reader.
  const [seen, setSeen] = useState<ReadonlySet<string>>(() => new Set());
  const unseen = list.filter((d) => d.state === "open" && !seen.has(d.id));
  if (unseen.length > 0) setSeen(new Set([...seen, ...unseen.map((d) => d.id)]));
  return (
    <div className="stack chat-waits">
      <p className="chat-plain-text"><TaskLink id={taskId} title={b.title} /></p>
      {q.isPending && <Skeleton variant="card" />}
      {q.isError && !q.data && <ErrorState message={t("decisions.loadFailed")} onRetry={() => void q.refetch()} />}
      {list.filter((d) => d.state === "open" || seen.has(d.id)).map((d) => (
        <Decision key={d.id} taskId={taskId} d={d} canAnswer={!!q.data?.canAnswer} userId={userId} onClosed={() => void q.refetch()} />
      ))}
    </div>
  );
}

function Merge({ blocker: b }: { blocker: Blocker }) {
  const { t } = useTranslation();
  const heading = useId();
  return (
    <DecisionShell state="open" heading={t("projectChat.waits.merge")} headingId={heading} context={<TaskLink id={b.taskId!} title={b.title} />}>
      <p className="decision-card-status">{t("projectChat.waits.mergeHint")}</p>
      {inPanel(b.where.href) && (
        <div className="actions chat-waits-actions">
          <Link className={buttonClass("secondary", "sm")} to={b.where.href}>{t("projectChat.waits.review")}</Link>
        </div>
      )}
    </DecisionShell>
  );
}

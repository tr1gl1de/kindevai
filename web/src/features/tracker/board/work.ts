import type { TFunction } from "i18next";
import type { AgentQueues, Board, QueueItem } from "../../../api/types";
import { agentLabel } from "../../../ui/labels";

// KIN-278: what an agent does with a card now, from the agents' queue (GET /api/agent-queues): the board itself knows
// only the state of the card's task.

const ENDED = ["COMPLETED", "FAILED", "CANCELLED"];

/** Whether any card has a task an agent may be at: without one the board does not ask for the queue. */
export const hasAgentWork = (b: Board | undefined) => !!b?.issues.some((c) => c.task && !ENDED.includes(c.task.state));

/** The queue's items by task, the telling one first: what runs, then what starts first, then what is on hold. */
export function workByTask(q: Pick<AgentQueues, "running" | "queue"> | undefined): Map<string, QueueItem[]> {
  const out = new Map<string, QueueItem[]>();
  for (const it of q ? [...q.running, ...q.queue] : []) {
    const items = out.get(it.taskId);
    if (items) items.push(it);
    else out.set(it.taskId, [it]);
  }
  return out;
}

/** "Claude Code · Coding", "Codex · No. 3 in the queue"; "" when the queue says nothing about the card's task. */
export function workLine(t: TFunction, items: QueueItem[] | undefined, blockedSaid: boolean): string {
  const lead = items?.[0];
  if (!lead) return "";
  // Parallel steps of one task may run with different CLIs.
  const same = items.filter((it) => (lead.status === "running" ? it.status === "running" : it === lead));
  const agents = [...new Set(same.flatMap((it) => (it.agent ? [agentLabel(t, it.agent)] : [])))].join(", ");
  const wait = lead.waitReason && !blockedSaid ? t(`queues.wait_${lead.waitReason}`) : "";
  const what =
    lead.status === "running" ? wait || (lead.phase ? t(`queues.phase_${lead.phase}`) : "")
    : lead.position === 1 ? t("board.queueNext")
    : lead.position > 1 ? t("board.queuePosition", { n: lead.position })
    : wait;
  return [agents, what].filter(Boolean).join(" · ");
}

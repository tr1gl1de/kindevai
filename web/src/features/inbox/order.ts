import type { WaitingEntry, WaitingItem } from "./waiting";

/** An entry with the alert that joined it sorts as the two did apart. */
const parts = (e: WaitingEntry): WaitingEntry[] =>
  e.type !== "alert" && e.joined ? [e, { type: "alert", id: e.joined.id, alert: e.joined }] : [e];

const since = (e: WaitingEntry) =>
  e.type === "approval" ? e.approval.requestedAt : e.type === "blocker" ? e.blocker.since : e.alert.firstSeenAt;
const rank = (e: WaitingEntry) =>
  e.type === "alert" ? ({ critical: 0, warning: 3, info: 5 }[e.alert.severity]) : e.type === "blocker" ? 2 : e.ready ? 1 : 4;

/** A critical failure goes first, then decisions, blockers and the other failures, what is only for information last; the longest wait first in each. */
export function byUrgency(items: readonly WaitingItem[]): WaitingItem[] {
  return items
    .map((item) => {
      const entries = item.entries.flatMap(parts);
      return { item, rank: Math.min(...entries.map(rank)), since: Math.min(...entries.map((e) => Date.parse(since(e)))) };
    })
    .sort((x, y) => x.rank - y.rank || x.since - y.since)
    .map((o) => o.item);
}

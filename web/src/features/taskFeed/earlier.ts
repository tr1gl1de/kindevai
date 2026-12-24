// The older part of a task's two long histories (KIN-435). The poll reads the newest page only; an older page is read once,
// from the message it ends before, and kept beside it. Messages that a growing chat pushes out of the newest page move over
// here, so the two always meet: a history has no hole that nobody can see.
import { useMutation, useQuery, useQueryClient, type QueryClient } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { DiscussionMessage, DiscussionThread, TaskChat, TaskChatMessage } from "../../api/types";

/** The task chat and the plan discussion: their queries' first key, their address, their messages. */
const SOURCES = {
  chat: { key: "task-chat", path: "chat" },
  plan: { key: "plan-discussion", path: "discussion" },
} as const;
export type EarlierSource = keyof typeof SOURCES;
interface Message {
  id: string;
  createdAt: string;
}
interface Page<M> {
  messages: M[];
  /** Older ones exist. */
  earlier?: boolean;
}

const key = (source: EarlierSource, taskId: string) => ["talk-earlier", source, taskId] as const;
const newestKey = (source: EarlierSource, taskId: string) => [SOURCES[source].key, taskId] as const;

/** `newer` counts where both have a message. */
function joined<M extends Message>(older: M[], newer: M[]): M[] {
  const ids = new Set(newer.map((m) => m.id));
  return [...older.filter((m) => !ids.has(m.id)), ...newer];
}

/** A newest page was read: what it no longer holds of the one before goes to the older part. */
export function keepEarlier<T extends Page<Message>>(qc: QueryClient, source: EarlierSource, taskId: string, got: T): T {
  const was = qc.getQueryData<Page<Message>>(newestKey(source, taskId));
  const older = qc.getQueryData<Page<Message>>(key(source, taskId));
  const first = got.messages[0];
  if (!first || !got.earlier || (!was && !older)) {
    if (older) qc.removeQueries({ queryKey: key(source, taskId) }); // nothing is older, or it is not known to meet
    return got;
  }
  const now = new Set(got.messages.map((m) => m.id));
  if (!was?.messages.some((m) => now.has(m.id))) {
    qc.removeQueries({ queryKey: key(source, taskId) }); // more came than a page holds: between the two would be a hole
    return got;
  }
  const out = was.messages.filter((m) => !now.has(m.id) && Date.parse(m.createdAt) <= Date.parse(first.createdAt));
  if (out.length > 0) {
    qc.setQueryData<Page<Message>>(key(source, taskId), { messages: joined(older?.messages ?? [], out), earlier: older ? older.earlier : was.earlier });
  }
  return got;
}

/** The history as far back as it was read; undefined while its newest page is not there. */
function useWhole<M extends Message, T extends Page<M>>(source: EarlierSource, taskId: string, newest: T | undefined): T | undefined {
  // Never fetched: the cache is filled by keepEarlier and useReadEarlier, and lives as long as somebody looks.
  const older = useQuery<Page<M>>({ queryKey: key(source, taskId), queryFn: () => ({ messages: [] }), enabled: false }).data;
  if (!newest || !older) return newest;
  return { ...newest, messages: joined(older.messages, newest.messages), earlier: older.earlier };
}
export const useWholeChat = (taskId: string, newest: TaskChat | undefined) => useWhole<TaskChatMessage, TaskChat>("chat", taskId, newest);
export const useWholePlan = (taskId: string, newest: DiscussionThread | undefined) => useWhole<DiscussionMessage, DiscussionThread>("plan", taskId, newest);

/** Reads the page before what is shown of these histories. */
export function useReadEarlier(taskId: string) {
  const qc = useQueryClient();
  const firstOf = (source: EarlierSource) =>
    (qc.getQueryData<Page<Message>>(key(source, taskId)) ?? qc.getQueryData<Page<Message>>(newestKey(source, taskId)))?.messages[0]?.id;
  return useMutation({
    mutationFn: (sources: EarlierSource[]) => Promise.all(sources.map(async (source) => {
      const before = firstOf(source);
      if (!before) return;
      const page = await api<Page<Message>>("GET", `/api/tasks/${encodeURIComponent(taskId)}/${SOURCES[source].path}?before=${encodeURIComponent(before)}`);
      if (firstOf(source) !== before) return; // the history moved on meanwhile: this page would not meet it
      qc.setQueryData<Page<Message>>(key(source, taskId), (older) => ({ messages: joined(page.messages, older?.messages ?? []), earlier: page.earlier }));
    })),
  });
}

/** A sent file was deleted: its row in an older page says so, as the newest page's will when it is read again. */
export function fileDeleted(qc: QueryClient, taskId: string, fileId: string) {
  qc.setQueryData<Page<DiscussionMessage>>(key("plan", taskId), (older) => older && {
    ...older,
    messages: older.messages.map((m) => (m.attachments?.some((a) => a.id === fileId)
      ? { ...m, attachments: m.attachments.map((a) => (a.id === fileId ? { ...a, purgedAt: new Date().toISOString(), purgeReason: "deleted" as const } : a)) } : m)),
  });
}

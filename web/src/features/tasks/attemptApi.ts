import { useQuery } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import { api } from "../../api/client";
import type { AttemptEventPage, AttemptWorkspace } from "../../api/types";
import { path } from "./api";

// KIN-190: an attempt's workspace and log, which only the task page shows; apart from api.ts so the app shell's task
// queries do not bring them to the first visit.

const workspaceKey = (id: string, step: string, fence: number) => ["tasks", "workspace", id, step, fence] as const;

/** A running attempt's workspace reports change rarely (prepared once, changes at the end): poll them gently. */
export const WORKSPACE_REFRESH_MS = 10_000;

/** An attempt's latest workspace reports (KIN-70), refreshed while the attempt runs. */
export function useAttemptWorkspace(taskId: string, stepId: string, fence: number, isLive: boolean) {
  return useQuery({
    queryKey: workspaceKey(taskId, stepId, fence),
    queryFn: ({ signal }) =>
      api<AttemptWorkspace>("GET", `${path(taskId)}/steps/${encodeURIComponent(stepId)}/attempts/${fence}/workspace`, undefined, signal),
    refetchInterval: isLive ? WORKSPACE_REFRESH_MS : false,
  });
}

/** One line of an attempt's log: an output chunk or a lifecycle event. */
export interface LogEntry {
  seq: number;
  kind: string;
  at: string;
  stream?: string;
  text: string;
  bytes?: number;
  omitted?: boolean;
}

/** The UI keeps at most this much of an attempt's log; older entries are dropped (and the view says so). */
export const MAX_LOG_CHARS = 256 * 1024;
/** Pause between polls while the attempt runs (a full page is followed up right away). */
export const LOG_POLL_MS = 2000;
/** Failed reads retried (with a growing pause) before the log shows an error. */
const LOG_RETRIES = 3;

export interface AttemptLogState {
  entries: LogEntry[];
  trimmed: boolean;
  loading: boolean;
  error: unknown;
}

const sleep = (ms: number, signal: AbortSignal) =>
  new Promise<void>((resolve) => {
    const t = window.setTimeout(resolve, ms);
    signal.addEventListener(
      "abort",
      () => {
        window.clearTimeout(t);
        resolve();
      },
      { once: true },
    );
  });

/**
 * Streams an attempt's recorded events by polling with a cursor: one request at a time (backpressure: the next
 * page is asked for only after the previous one arrived), at most 32 events per page, a bounded buffer in memory.
 * While the attempt is live the log is polled every LOG_POLL_MS; once it ended, the remaining pages are read and
 * polling stops. Mount it with a new key to start over (retry after an error).
 */
export function useAttemptLog(taskId: string, stepId: string, fence: number, isLive: boolean): AttemptLogState {
  const [entries, setEntries] = useState<LogEntry[]>([]);
  const [trimmed, setTrimmed] = useState(false);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<unknown>(null);
  const liveRef = useRef(isLive);
  useEffect(() => {
    liveRef.current = isLive;
  }, [isLive]);

  useEffect(() => {
    const ctl = new AbortController();
    const base = `${path(taskId)}/steps/${encodeURIComponent(stepId)}/attempts/${fence}/events`;
    let after = 0;
    let size = 0;
    const buf: LogEntry[] = [];
    void (async () => {
      try {
        for (;;) {
          const wasLive = liveRef.current;
          let page: AttemptEventPage | undefined;
          for (let failures = 0; !page; failures++) {
            try {
              page = await api<AttemptEventPage>("GET", `${base}?after=${after}`, undefined, ctl.signal);
            } catch (e) {
              // A transient failure keeps the cursor and the buffer: try again a few times before showing it.
              if (ctl.signal.aborted || failures >= LOG_RETRIES) throw e;
              await sleep(LOG_POLL_MS * (failures + 1), ctl.signal);
              if (ctl.signal.aborted) return;
            }
          }
          if (ctl.signal.aborted) return;
          if (page.events.length > 0) {
            const add = page.events.map<LogEntry>((e) => ({
              seq: e.seq,
              kind: e.kind,
              at: e.at,
              stream: e.stream,
              text: e.data ?? e.reason ?? "",
              bytes: e.bytes,
              omitted: e.omitted,
            }));
            buf.push(...add);
            size += add.reduce((n, e) => n + e.text.length, 0);
            let cut = 0;
            while (size > MAX_LOG_CHARS && cut < buf.length - 1) size -= buf[cut++]?.text.length ?? 0;
            if (cut > 0) {
              buf.splice(0, cut);
              setTrimmed(true);
            }
            setEntries([...buf]);
          }
          setLoading(false);
          after = page.next;
          if (page.more) continue;
          if (!wasLive) return; // the attempt had ended before this read: nothing more will come
          await sleep(LOG_POLL_MS, ctl.signal);
          if (ctl.signal.aborted) return;
        }
      } catch (e) {
        if (!ctl.signal.aborted) {
          setError(e);
          setLoading(false);
        }
      }
    })();
    return () => ctl.abort();
  }, [taskId, stepId, fence]);

  return { entries, trimmed, loading, error };
}

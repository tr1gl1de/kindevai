import { useEffect, useState } from "react";
import { ApiError, api } from "../../api/client";
import type { ToolCalls } from "../../api/types";
import { ToolCallList } from "../../ui/ToolCalls";
import { usePaused } from "./paused";

/** Pause between reads of a running attempt's tool calls, and the longest one after failed reads. */
export const TOOLS_POLL_MS = 2000;
export const MAX_TOOLS_BACKOFF_MS = 30_000;

/**
 * The pause before the next read (as the task chat's liveDelay): the usual pace; after `failures` failed reads in a row
 * the longer of the server's Retry-After (`retryAfterSec`) and a doubling backoff, at most MAX_TOOLS_BACKOFF_MS.
 */
export function toolsDelay(failures: number, retryAfterSec = 0): number {
  if (failures <= 0) return TOOLS_POLL_MS;
  return Math.min(MAX_TOOLS_BACKOFF_MS, Math.max(retryAfterSec * 1000, TOOLS_POLL_MS * 2 ** Math.min(failures, 10)));
}

/**
 * KIN-497: the tool calls of a running attempt (the task talk's current step, the plan chat's answer being written),
 * read again every TOOLS_POLL_MS while it runs and the page is shown. Each read gives the newest calls whole; nothing is
 * cached. A failed read (5xx, 429, the network) backs off (toolsDelay); a reader who may no longer see the attempt (401,
 * 403, 404) is not asked again. Untrusted text, shown as text.
 */
export function AttemptToolCalls({ taskId, stepId, fence, live }: { taskId: string; stepId: string; fence: number; live: boolean }) {
  const [tools, setTools] = useState<ToolCalls | undefined>();
  const paused = usePaused(); // each read gives the newest calls whole: nothing to carry over a pause
  useEffect(() => {
    if (!live || paused) return;
    const ctl = new AbortController();
    const url = `/api/tasks/${encodeURIComponent(taskId)}/steps/${encodeURIComponent(stepId)}/attempts/${fence}/tools`;
    let timer = 0;
    let failures = 0;
    let retryAfter = 0;
    const read = async () => {
      timer = 0;
      if (!document.hidden) {
        try {
          const r = await api<ToolCalls>("GET", url, undefined, ctl.signal);
          if (ctl.signal.aborted) return;
          failures = 0;
          setTools(r);
        } catch (e) {
          if (ctl.signal.aborted) return;
          if (e instanceof ApiError && [401, 403, 404].includes(e.status)) {
            setTools(undefined);
            return; // no longer for this reader
          }
          failures++;
          retryAfter = e instanceof ApiError && typeof e.body?.retryAfterSec === "number" ? e.body.retryAfterSec : 0;
        }
      }
      timer = window.setTimeout(() => void read(), toolsDelay(failures, retryAfter));
    };
    void read();
    return () => {
      ctl.abort();
      if (timer) window.clearTimeout(timer);
    };
  }, [taskId, stepId, fence, live, paused]);
  return <ToolCallList tools={tools} />;
}

import { useEffect, useState } from "react";
import { ApiError, api } from "../../api/client";
import type { ToolCalls } from "../../api/types";
import { ToolCallList } from "../../ui/ToolCalls";

/** Pause between reads of a running attempt's tool calls. */
export const TOOLS_POLL_MS = 2000;

/**
 * KIN-497: the tool calls of a running attempt (the task talk's current step, the plan chat's answer being written),
 * read again every TOOLS_POLL_MS while it runs and the page is shown. Each read gives the newest calls whole; nothing is
 * cached. A reader who may no longer see the attempt (401, 403, 404) is not asked again. Untrusted text, shown as text.
 */
export function AttemptToolCalls({ taskId, stepId, fence, live }: { taskId: string; stepId: string; fence: number; live: boolean }) {
  const [tools, setTools] = useState<ToolCalls | undefined>();
  useEffect(() => {
    if (!live) return;
    const ctl = new AbortController();
    const url = `/api/tasks/${encodeURIComponent(taskId)}/steps/${encodeURIComponent(stepId)}/attempts/${fence}/tools`;
    let timer = 0;
    const read = async () => {
      timer = 0;
      if (!document.hidden) {
        try {
          const r = await api<ToolCalls>("GET", url, undefined, ctl.signal);
          if (ctl.signal.aborted) return;
          setTools(r);
        } catch (e) {
          if (ctl.signal.aborted) return;
          if (e instanceof ApiError && [401, 403, 404].includes(e.status)) {
            setTools(undefined);
            return; // no longer for this reader
          }
        }
      }
      timer = window.setTimeout(() => void read(), TOOLS_POLL_MS);
    };
    void read();
    return () => {
      ctl.abort();
      if (timer) window.clearTimeout(timer);
    };
  }, [taskId, stepId, fence, live]);
  return <ToolCallList tools={tools} />;
}

import { useEffect, useRef, useState } from "react";
import { ApiError, api } from "../../api/client";
import type { AttemptThinking } from "../../api/types";
import { usePaused } from "./paused";

/** The attempt whose agent is followed. */
export interface ThinkingOf {
  taskId: string;
  stepId: string;
  fence: number;
}

/** What the view needs to know; `text` is untrusted and stays in this page's memory only. */
export interface Thinking {
  /** undefined until the first answer. */
  state?: AttemptThinking["state"];
  text: string;
  /** The earlier part is gone (the panel and this page keep the last part only). */
  cut: boolean;
  /** The agent is thinking right now. */
  active: boolean;
  /** The last reads failed; they go on. */
  failed: boolean;
}

/** Pause between reads while the text is followed, and while only the sign of life is shown. */
export const FOLLOW_MS = 1500;
export const PEEK_MS = 5000;
/** The page keeps at most this much. */
export const MAX_THINKING_CHARS = 48 * 1024;
const FAILURES = 3;

const EMPTY: Thinking = { text: "", cut: false, active: false, failed: false };

/**
 * KIN-371: follows what the agent of a running attempt thinks, one read at a time. Closed (`follow` false) it asks only
 * whether the agent is thinking. Knows nothing of how or where it is shown. The text is kept in no cache: it is gone
 * when the component is, and when the attempt ends.
 */
export function useThinking({ taskId, stepId, fence }: ThinkingOf, follow: boolean): Thinking {
  const [thinking, setThinking] = useState(EMPTY);
  // KIN-579: a pause is not a restart: the reading stops and goes on from its cursor, like a tab of the browser in the back.
  const paused = usePaused();
  const held = useRef(paused);
  const wake = useRef<() => void>(undefined);
  useEffect(() => {
    held.current = paused;
    if (!paused) wake.current?.();
  }, [paused]);

  useEffect(() => {
    const ctl = new AbortController();
    const url = `/api/tasks/${encodeURIComponent(taskId)}/steps/${encodeURIComponent(stepId)}/attempts/${fence}/thinking`;
    let timer = 0;
    let after = 0;
    let text = "";
    let cut = false;
    let failures = 0;
    let done = false;
    let busy = false; // one read at a time: two from one cursor would double the text
    const read = async () => {
      window.clearTimeout(timer);
      timer = 0;
      if (busy || done || ctl.signal.aborted || document.hidden || held.current) return; // nobody looks: the next read is when somebody does
      busy = true;
      try {
        const r = await api<AttemptThinking>("GET", `${url}?${follow ? `after=${after}` : "peek=1"}`, undefined, ctl.signal);
        if (ctl.signal.aborted) return;
        failures = 0;
        if (follow && r.state === "text") {
          if (r.from !== after) {
            text = ""; // what was between is gone, or the panel started anew
            cut = r.from > 0;
          }
          text += r.text ?? "";
          if (text.length > MAX_THINKING_CHARS) {
            text = text.slice(-MAX_THINKING_CHARS);
            cut = true;
          }
          after = r.next;
        }
        if (r.state !== "text") text = "";
        setThinking({ state: r.state, text, cut, active: r.active, failed: false });
        done = r.state === "ended" || r.state === "off";
        if (done) return;
        busy = false;
      } catch (e) {
        if (ctl.signal.aborted) return;
        if (e instanceof ApiError && [401, 403, 404].includes(e.status)) {
          done = true;
          setThinking({ ...EMPTY, state: "off" }); // no longer for this reader
          return;
        }
        if (++failures === FAILURES) setThinking((was) => ({ ...was, active: false, failed: true }));
        busy = false;
      }
      timer = window.setTimeout(() => void read(), follow && failures === 0 ? FOLLOW_MS : PEEK_MS);
    };
    void read();
    const onVisible = () => void read();
    wake.current = onVisible;
    document.addEventListener("visibilitychange", onVisible);
    return () => {
      ctl.abort();
      document.removeEventListener("visibilitychange", onVisible);
      window.clearTimeout(timer);
      setThinking((was) => ({ ...EMPTY, state: was.state, active: was.active }));
    };
  }, [taskId, stepId, fence, follow]);

  return thinking;
}

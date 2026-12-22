// KIN-580: the words of a chat field that were not sent yet. One per person and place, on this device (drafts.ts), so that a
// reload, a closed tab, a new release or an expired session loses nothing; where the device keeps nothing, for as long as the
// page lives. Never for a field that takes a password, a token or a code.
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { holdClosing } from "../telegram/webapp";
import { dropDraft, elsewhere, loadDraft, looksSecret, saveNow, saveText, watchDraft } from "./drafts";
import { DRAFT_TTL_MS, kept, session } from "./forget";
import { newRequestKey } from "./requestKey";

const SAVE_AFTER_MS = 300;

type Value = { title: string; text: string; requestKey?: string; sent?: string };
type State = { place: string; text: string; restored: boolean; other?: string; own: boolean };

const held = (place: string): Value | undefined => {
  const part = kept.get(place) as { at: number; value: Value } | undefined;
  return part && Date.now() - part.at < DRAFT_TTL_MS ? part.value : undefined;
};
const hold = (place: string, value: Value) => kept.set(place, { at: Date.now(), value });

/** What waits to be written, by place: typing writes to the device once it pauses, and at once when the page is left. */
const waiting = new Map<string, { timer: number; write: () => void }>();
const flush = (place: string) => {
  const w = waiting.get(place);
  if (!w) return;
  cancel(place);
  w.write();
};
const cancel = (place: string) => {
  window.clearTimeout(waiting.get(place)?.timer);
  waiting.delete(place);
};
/** The places whose words the database has not confirmed yet, with the session they were typed in. */
const unsaved = new Map<string, number>();
/** A reload, a closed tab, a phone that switches apps: what the database may not get in time is written at once. */
const leave = () => {
  for (const [place, since] of unsaved) {
    const value = held(place);
    if (value) saveNow(place, value, since);
  }
  [...waiting.keys()].forEach(flush);
};
window.addEventListener("pagehide", leave);
document.addEventListener("visibilitychange", () => document.visibilityState === "hidden" && leave());

const initial = (place: string): State => {
  const text = held(place)?.text ?? "";
  const heard = elsewhere.get(place);
  return { place, text, restored: text !== "", other: heard?.since === session() ? heard.text : undefined, own: false };
};

/**
 * `place` is "<person>/chat/<kind>/<id>" ("" while it is not known who writes: then nothing is kept). `setText` may be called
 * after the field is gone, so a send that ends later still clears what it sent, and only that.
 */
export function useDraft(place: string) {
  const [state, setState] = useState(() => initial(place));
  let shown = state;
  if (state.place !== place) {
    // Words typed before the person was known stay, and go to their place.
    shown = !state.place && state.text ? { ...state, place } : initial(place);
    setState(shown);
  }
  const latest = useRef(shown);
  useLayoutEffect(() => {
    latest.current = shown;
  });
  const self = useRef<object>({});
  // The drafts as they were when this field was first written in: after a sign-out it writes nothing more.
  const since = useRef<number>(undefined);

  const persist = (at: string, now: boolean) => {
    const from = self.current;
    const opened = (since.current ??= session());
    cancel(at);
    unsaved.set(at, opened);
    const write = () => {
      const value = held(at);
      if (value) {
        void saveText(at, value, opened, from).then((written) => {
          if (written && held(at)?.text === value.text) unsaved.delete(at);
        });
      }
    };
    if (now) return write();
    waiting.set(at, { write, timer: window.setTimeout(() => flush(at), SAVE_AFTER_MS) });
  };

  const show = (patch: (s: State) => Partial<State>) => setState((s) => (s.place === place ? { ...s, ...patch(s) } : s));

  const setText = (next: string | ((now: string) => string)) => {
    const now = place ? (held(place)?.text ?? "") : latest.current.text;
    const text = typeof next === "function" ? next(now) : next;
    show((s) => ({ text, own: true, restored: s.restored && text !== "", other: text === "" ? undefined : s.other }));
    latest.current = { ...latest.current, text };
    if (!place || text === now) return;
    if (text === "") {
      cancel(place);
      unsaved.delete(place);
      kept.delete(place);
      elsewhere.delete(place);
      void dropDraft(place, self.current);
      return;
    }
    hold(place, { title: "", text });
    persist(place, false);
  };

  useEffect(() => {
    if (!place) return;
    let current = true;
    if (latest.current.text && !held(place)) {
      hold(place, { title: "", text: latest.current.text });
      persist(place, false);
    } else if (!held(place)) {
      void loadDraft(place).then((d) => {
        if (!current || !d?.text || held(place) || latest.current.text) return; // what was typed meanwhile wins
        hold(place, { title: "", text: d.text, requestKey: d.requestKey, sent: d.sent });
        setState((s) => (s.place === place ? { ...s, text: d.text, restored: true } : s));
      });
    }
    const stop = watchDraft(place, self.current, (value) => {
      const incoming = value?.text ?? "";
      setState((s) => {
        if (s.place !== place) return s;
        if (incoming === s.text) return { ...s, other: undefined };
        // Follow the other tab only where that loses nothing: nothing typed here, or its words continue these.
        if (!s.own || !s.text || incoming.startsWith(s.text)) {
          if (incoming) hold(place, { title: "", text: incoming });
          else kept.delete(place);
          return { ...s, text: incoming, own: false, restored: false, other: undefined };
        }
        return { ...s, other: incoming || undefined };
      });
    });
    return () => {
      current = false;
      stop();
      flush(place);
    };
    // oxlint-disable-next-line react-hooks/exhaustive-deps, react/exhaustive-effect-dependencies -- once for a place; the rest is read through refs
  }, [place]);

  const nonEmpty = shown.text.trim() !== "";
  useEffect(() => (nonEmpty ? holdClosing() : undefined), [nonEmpty]);

  return {
    text: shown.text,
    setText,
    /** The words came from the device (or an earlier visit of this page), not from the keyboard just now. */
    restored: shown.restored,
    /** It looks like a key or a token: kept while the page is open, never written to the device. */
    secret: looksSecret(shown.text),
    /** Another tab's different words for this place. */
    other: shown.other,
    takeOther: () => {
      elsewhere.delete(place);
      if (shown.other !== undefined) setText(shown.other);
      show(() => ({ other: undefined, restored: false }));
    },
    discard: () => setText(""),
    /**
     * One request key for these words (KIN-397), kept with the draft: sending them again, after a lost answer or a reload,
     * gives the first one back instead of a second.
     */
    requestKey: (sending: string): string => {
      const value = place ? held(place) : undefined;
      if (value?.requestKey && value.sent === sending) return value.requestKey;
      const requestKey = newRequestKey();
      if (value) {
        hold(place, { ...value, requestKey, sent: sending });
        persist(place, true);
      }
      return requestKey;
    },
  };
}

export type ChatDraft = ReturnType<typeof useDraft>;

// KIN-580: the words of a chat field that were not sent yet, one per person and place (textDrafts.ts), so that a reload, a
// closed tab, a new release or an expired session loses nothing. Never for a field that takes a password, a token or a code.
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { holdClosing } from "../telegram/webapp";
import { session } from "./forget";
import { newRequestKey } from "./requestKey";
import { looksSecret } from "./secret";
import { MAX_CHARS, readText, removeText, watchText, writeText } from "./textDrafts";

type State = { place: string; text: string; restored: boolean; other?: string; own: boolean };

const initial = (place: string): State => {
  const text = (place && readText(place)?.text) || "";
  return { place, text, restored: text !== "", own: false };
};

/** The field is empty, or what was sent or discarded leaves it: only the entry that holds those words goes with them. */
const forget = (place: string, words: string, from: object) => {
  const stored = readText(place);
  if (stored && stored.text.trim() === words.trim()) removeText(place, from);
  else if (stored) writeText(place, { text: stored.text }, from); // other words (another tab's): they stay
};

/**
 * `place` is "<person>/chat/<kind>/<id>" ("" while it is not known who writes: then nothing is kept). `setText` and
 * `delivered` may be called after the field is gone, so a send that ends later still clears what it sent, and only that.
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
  // The drafts as they were when this field was first written in: after a sign-out it writes nothing more.
  const since = useRef<number>(undefined);
  const self = useRef<object>({});
  const signedOut = () => (since.current ??= session()) !== session();

  const show = (patch: (s: State) => Partial<State>) => setState((s) => (s.place === place ? { ...s, ...patch(s) } : s));
  const current = () => (place ? (readText(place)?.text ?? "") : latest.current.text);

  const setText = (next: string) => {
    const was = latest.current.place === place ? latest.current.text : current();
    latest.current = { ...latest.current, text: next, own: true };
    show((s) => ({ text: next, own: true, restored: s.restored && next !== "" }));
    if (!place || signedOut()) return;
    if (next === "") forget(place, was, self.current);
    else writeText(place, { ...readText(place), text: next }, self.current);
  };

  /** `words` were taken by the server: they leave the field and the device; what was typed meanwhile stays. */
  const delivered = (words: string) => {
    if (latest.current.place === place && latest.current.text.trim() === words) {
      latest.current = { ...latest.current, text: "" };
    }
    show((s) => (s.text.trim() === words ? { text: "", restored: false } : {}));
    if (place && !signedOut()) forget(place, words, self.current);
  };

  useEffect(() => {
    if (!place) return;
    const from = self.current;
    if (latest.current.text && !readText(place)) writeText(place, { text: latest.current.text }, from);
    const hear = (incoming: string | undefined, before: string) => {
      const s = latest.current;
      if (s.place !== place) return;
      // Follow only where that loses nothing: nothing typed here, or these words are an earlier part of the other's.
      const follow = !s.own || !s.text;
      if (incoming === undefined) {
        // Sent or discarded there.
        if (follow || before.startsWith(s.text)) {
          latest.current = { ...s, text: "", own: false };
          setState((x) => ({ ...x, text: "", own: false, restored: false, other: undefined }));
        } else {
          writeText(place, { text: s.text }, from); // other words typed here keep their copy on the device
          setState((x) => ({ ...x, other: undefined }));
        }
      } else if (incoming === s.text) {
        setState((x) => ({ ...x, other: undefined }));
      } else if (follow || incoming.startsWith(s.text)) {
        latest.current = { ...s, text: incoming, own: false };
        setState((x) => ({ ...x, text: incoming, own: false, restored: false, other: undefined }));
      } else {
        setState((x) => ({ ...x, other: incoming || undefined }));
      }
    };
    return watchText(place, from, hear);
  }, [place]);

  const nonEmpty = shown.text.trim() !== "";
  useEffect(() => (nonEmpty ? holdClosing() : undefined), [nonEmpty]);

  return {
    text: shown.text,
    setText,
    delivered,
    /** The words came from the device (or an earlier visit of this page), not from the keyboard just now. */
    restored: shown.restored,
    /** It looks like a key or a token: kept while the page is open, never written to the device. */
    secret: looksSecret(shown.text),
    /** Longer than a draft may be: kept while the page is open only. */
    tooLong: shown.text.length > MAX_CHARS,
    /** Another tab's different words for this place. */
    other: shown.other,
    takeOther: () => {
      if (shown.other !== undefined) setText(shown.other);
      show(() => ({ other: undefined, restored: false }));
    },
    discard: () => setText(""),
    /**
     * One request key for these words (KIN-397), kept with the draft: sending them again, after a lost answer, a reload or
     * from another tab, gives the first one back instead of a second.
     */
    requestKey: (sending: string): string => {
      const value = place ? readText(place) : undefined;
      if (value?.requestKey && value.sent === sending) return value.requestKey;
      const requestKey = newRequestKey();
      if (place && !signedOut()) writeText(place, { text: value?.text ?? latest.current.text, requestKey, sent: sending }, self.current);
      return requestKey;
    },
  };
}

export type ChatDraft = ReturnType<typeof useDraft>;

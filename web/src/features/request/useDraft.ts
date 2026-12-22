// KIN-580: the words of a chat field that were not sent yet, one per person and place (textDrafts.ts), so that a reload, a
// closed tab, a new release or an expired session loses nothing. Never for a field that takes a password, a token or a code.
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { holdClosing } from "../telegram/webapp";
import { live, session } from "./forget";
import { newRequestKey } from "./requestKey";
import { looksSecret } from "./secret";
import { forgetText, MAX_CHARS, readOwn, readText, watchText, writeText } from "./textDrafts";

type State = { place: string; text: string; restored: boolean };

const initial = (place: string): State => {
  const text = (place && readText(place)?.text) || "";
  return { place, text, restored: text !== "" };
};

/**
 * `place` is "<person>/chat/<kind>/<id>" ("" while it is not known who writes: then nothing is kept). The words on screen are
 * this tab's: no other tab fills, clears or rewrites them. `delivered` may be called after the field is gone, so a send that
 * ends later still clears what it sent, and only that.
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
  // The session the field was opened in: after a sign-out, here or in another tab, it writes nothing more.
  const [since] = useState(session);
  const self = useRef<object>({});

  /** The new words, on screen. */
  const show = (patch: (s: State) => Partial<State>) => {
    if (latest.current.place === place) latest.current = { ...latest.current, ...patch(latest.current) };
    setState((s) => (s.place === place ? { ...s, ...patch(s) } : s));
  };

  const setText = (next: string) => {
    const was = latest.current.place === place ? latest.current.text : "";
    show((s) => ({ text: next, restored: s.restored && next !== "" }));
    if (!place || !live(since)) return;
    if (next === "") forgetText(place, was, self.current);
    else writeText(place, { ...readOwn(place), text: next }, self.current);
  };

  /** `words` were taken by the server: they leave the field and the device; what was typed meanwhile stays. */
  const delivered = (words: string) => {
    show((s) => (s.text.trim() === words ? { text: "", restored: false } : {}));
    if (place && live(since)) forgetText(place, words, self.current);
  };

  useEffect(() => {
    if (!place) return;
    const from = self.current;
    if (latest.current.text && live(since) && !readOwn(place)) writeText(place, { ...readText(place), text: latest.current.text }, from);
    return watchText(place, from, (text, gone) =>
      setState((s) => {
        if (s.place !== place || (text === undefined && s.text.trim() !== gone)) return s;
        return { ...s, text: text ?? "", restored: false };
      }),
    );
  }, [place, since]);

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
    discard: () => setText(""),
    /**
     * One request key for these words (KIN-397), kept with the draft: sending them again, after a lost answer or a reload,
     * gives the first one back instead of a second.
     */
    requestKey: (sending: string): string => {
      const value = place ? readText(place) : undefined;
      if (value?.requestKey && value.sent === sending) return value.requestKey;
      const requestKey = newRequestKey();
      if (place && live(since)) writeText(place, { text: latest.current.text, requestKey, sent: sending }, self.current);
      return requestKey;
    },
  };
}

export type ChatDraft = ReturnType<typeof useDraft>;

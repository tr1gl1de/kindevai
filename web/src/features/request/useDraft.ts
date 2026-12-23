// KIN-580: the words of a chat field that were not sent yet, one per person and place (textDrafts.ts), so that a reload, a
// closed tab, a new release or an expired session loses nothing. Never for a field that takes a password, a token or a code.
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { holdClosing } from "../telegram/webapp";
import { live, session } from "./forget";
import { newRequestKey } from "./requestKey";
import { looksSecret } from "./secret";
import { dropOwn, forgetText, MAX_CHARS, onDevice, readOwn, readText, takeOver, watchText, writeText, type WrittenAs } from "./textDrafts";

type State = { place: string; text: string; as?: WrittenAs; restored: boolean };

const initial = (place: string): State => {
  const kept = place ? readText(place) : undefined;
  const text = kept?.text || "";
  return { place, text, as: text ? kept?.as : undefined, restored: text !== "" };
};

/**
 * `place` is "<person>/chat/<kind>/<id>" ("" while it is not known who writes: then nothing is kept). The words on screen are
 * this tab's: no other tab fills, clears or rewrites them. `delivered` may be called after the field is gone, so a send that
 * ends later still clears what it sent, and only that. `now`: what a message is here at the moment, kept with the words from
 * the first letter on (`as`), so that a reload or another screen does not turn them into something else unsaid (KIN-435).
 * `base` (KIN-609): what they are written over, kept the same way.
 */
export function useDraft(place: string, now?: WrittenAs, base?: string | (() => string)) {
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
  // The key of these words, held by the field too: another tab that was answered removes the device's copies, and sending
  // them from here must still give that one message back.
  const used = useRef<{ requestKey: string; sent: string }>(undefined);

  /** The new words, on screen. */
  const show = (patch: (s: State) => Partial<State>) => {
    if (latest.current.place === place) latest.current = { ...latest.current, ...patch(latest.current) };
    setState((s) => (s.place === place ? { ...s, ...patch(s) } : s));
  };

  const setText = (next: string) => {
    const was = latest.current.place === place ? latest.current.text : "";
    const as = next === "" ? undefined : was.trim() ? latest.current.as : now;
    show((s) => ({ text: next, as, restored: s.restored && next !== "" }));
    if (next === "") used.current = undefined;
    if (!place || !live(since)) return;
    if (next === "") forgetText(place, was, self.current);
    else writeText(place, { ...readOwn(place), text: next, as, ...(base !== undefined && !was.trim() ? { base: typeof base === "function" ? base() : base } : {}) }, self.current);
  };

  /** `words` were taken by the server: they leave the field and the device; what was typed meanwhile stays. */
  const delivered = (words: string) => {
    show((s) => (s.text.trim() === words ? { text: "", as: undefined, restored: false } : {}));
    const confirmed = used.current?.requestKey ?? (place ? readOwn(place)?.requestKey : undefined);
    used.current = undefined;
    if (place && live(since)) forgetText(place, words, self.current, confirmed);
  };

  /** KIN-581: `words` wait for the network elsewhere (unsent.ts) and leave the field; what was typed meanwhile stays. */
  const handOver = (words: string) => {
    if (latest.current.text.trim() !== words) return;
    used.current = undefined;
    show(() => ({ text: "", as: undefined, restored: false }));
    if (place && live(since)) dropOwn(place, words, self.current);
  };

  /** A message that did not go comes back, before what was typed meanwhile; alone, with its request key. */
  const putBack = (m: { text: string; as?: WrittenAs; requestKey?: string; sent?: string }, restored = false) => {
    const typed = latest.current.place === place ? latest.current.text : "";
    const as = m.as ?? now;
    if (typed.trim()) {
      setText(`${m.text}\n\n${typed}`);
      show(() => ({ as }));
      const own = place && live(since) ? readOwn(place) : undefined;
      if (own) writeText(place, { ...own, as }, self.current);
      return;
    }
    used.current = m.requestKey && m.sent !== undefined ? { requestKey: m.requestKey, sent: m.sent } : undefined;
    show(() => ({ text: m.text, as, restored }));
    if (place && live(since) && m.text) writeText(place, { text: m.text, as, requestKey: m.requestKey, sent: m.sent }, self.current);
  };

  useEffect(() => {
    if (!place) return;
    const from = self.current;
    const { requestKey, sent } = readText(place) ?? {};
    if (requestKey && sent !== undefined) used.current ??= { requestKey, sent };
    if (latest.current.text && live(since)) takeOver(place, latest.current.text, from);
    return watchText(place, from, (text, gone) =>
      setState((s) => {
        if (s.place !== place || (text === undefined && s.text.trim() !== gone)) return s;
        if (!text) used.current = undefined; // sent or discarded in another field of this tab
        return { ...s, text: text ?? "", as: text ? readOwn(place)?.as : undefined, restored: false };
      }),
    );
  }, [place, since]);

  const nonEmpty = shown.text.trim() !== "";
  useEffect(() => (nonEmpty ? holdClosing() : undefined), [nonEmpty]);

  return {
    text: shown.text,
    /** What they were begun as; unknown for words from before that was kept. */
    as: shown.as,
    setText,
    delivered,
    handOver,
    putBack,
    /** The words came from the device (or an earlier visit of this page), not from the keyboard just now. */
    restored: shown.restored,
    /** It looks like a key or a token: kept while the page is open, never written to the device. */
    secret: looksSecret(shown.text),
    /** Longer than a draft may be: kept while the page is open only. */
    tooLong: shown.text.length > MAX_CHARS,
    /** The words are not on the device (KIN-609): a reload would lose them. Read it where leaving is asked about. */
    get unsaved() {
      return !!place && shown.text !== "" && !onDevice(place, shown.text);
    },
    discard: () => setText(""),
    /** KIN-422: the request key these very words were sent under, if they were. */
    keySent: (): string | undefined => {
      const words = latest.current.text.trim();
      return words && used.current?.sent === words ? used.current.requestKey : undefined;
    },
    /** KIN-422: the person chose what the words shall be: another message, with a key of its own. */
    choose: (as: WrittenAs) => {
      used.current = undefined;
      show(() => ({ as }));
      const own = place && live(since) ? readOwn(place) : undefined;
      if (own) writeText(place, { text: own.text, as }, self.current);
    },
    /** The person changed what makes it this message beside its words (its files): it is another one, with a key of its own. */
    renew: () => {
      used.current = undefined;
      if (!place || !live(since)) return;
      const own = readOwn(place);
      if (own?.requestKey) writeText(place, { text: own.text, as: own.as }, self.current);
    },
    /**
     * One request key for these words (KIN-397), kept with the draft: sending them again, after a lost answer or a reload,
     * gives the first one back instead of a second. Of the words, not of what they are sent as: a message that arrived as a
     * plan message is not stored again as an instruction (KIN-435).
     */
    requestKey: (sending: string): string => {
      if (used.current?.sent === sending) return used.current.requestKey;
      const value = place ? readText(place) : undefined;
      const requestKey = value?.requestKey && value.sent === sending ? value.requestKey : newRequestKey();
      used.current = { requestKey, sent: sending };
      if (value?.requestKey === requestKey) return requestKey;
      if (place && live(since)) writeText(place, { text: latest.current.text, as: latest.current.as, requestKey, sent: sending }, self.current);
      return requestKey;
    },
  };
}

export type ChatDraft = ReturnType<typeof useDraft>;

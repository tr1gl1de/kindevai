import { FitAddon } from "@xterm/addon-fit";
import { Terminal, type ITheme } from "@xterm/xterm";
import "@xterm/xterm/css/xterm.css";
import { useCallback, useEffect, useId, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "../../../ui/Button";
import { ConfirmDialog } from "../../../ui/ConfirmDialog";
import { useNotify } from "../../../ui/notify";
import { openWithoutInlineStyles } from "./adoptStyles";
import { styleCellsThroughCssom } from "./cellStyles";
import { addTerminalMessages, TERMINAL_NS } from "./messages";
import { EXTRA_KEYS, applyModifiers, keySequence, type ExtraKeyId, type Modifier } from "./keys";
import { TerminalSocket, terminalURL, type ExitFrame, type OpenedFrame, type WarningFrame } from "./socket";

interface Props {
  runnerId: string;
  runnerName: string;
  /** Starts the open flow again (status, step-up): reconnecting is never automatic. */
  onReconnect: () => void;
  /** Removes the panel once the session has ended. */
  onClose: () => void;
}

type Phase = { phase: "connecting" } | { phase: "open"; opened: OpenedFrame; at: number } | { phase: "ended"; exit: ExitFrame };

/** Two Esc presses within this window leave the terminal (the first one still reaches the shell). */
const ESC_ESC_MS = 600;

/** xterm needs colours as values: they come from the --terminal-* brand tokens of the panel. */
function themeFrom(el: HTMLElement): ITheme {
  const css = getComputedStyle(el);
  const v = (name: string) => css.getPropertyValue(name).trim() || undefined;
  return {
    background: v("--terminal-bg"),
    foreground: v("--terminal-fg"),
    cursor: v("--terminal-cursor"),
    cursorAccent: v("--terminal-bg"),
    selectionBackground: v("--terminal-selection"),
    red: v("--terminal-red"),
    green: v("--terminal-green"),
    yellow: v("--terminal-yellow"),
    blue: v("--terminal-blue"),
  };
}

function clock(seconds: number): string {
  const s = Math.max(0, Math.round(seconds));
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}`;
}

/**
 * The runner terminal (KIN-140): xterm.js over the KIN-139 WebSocket. Loaded lazily — xterm is ~400 kB and only an
 * Owner who opens a terminal needs it. Always shows that the shell runs outside the task sandbox; the extra keys row
 * gives phones and the Telegram Mini App the keys their keyboards lack.
 */
export function TerminalPanel({ runnerId, runnerName, onReconnect, onClose }: Props) {
  const { i18n, t: tApp } = useTranslation();
  // TerminalSection adds the strings before opening the panel; this is a no-op then (no "added" event during render).
  useState(() => addTerminalMessages(i18n));
  const { t } = useTranslation(TERMINAL_NS);
  const notify = useNotify();
  const headingId = useId();
  const hintId = useId();
  const panelRef = useRef<HTMLElement>(null);
  const screenRef = useRef<HTMLDivElement>(null);
  const toolbarRef = useRef<HTMLDivElement>(null);
  const termRef = useRef<Terminal | null>(null);
  const sockRef = useRef<TerminalSocket | null>(null);
  const modsRef = useRef({ ctrl: false, alt: false });
  const lastInputRef = useRef(0);
  const pastingRef = useRef(false);
  const [mods, setMods] = useState({ ctrl: false, alt: false });
  const [state, setState] = useState<Phase>({ phase: "connecting" });
  const [warning, setWarning] = useState<WarningFrame | null>(null);
  // The countdowns: refreshed every second from the last input (kept in a ref so typing does not re-render).
  const [clockAt, setClockAt] = useState({ now: 0, lastInput: 0 });
  const [confirmEnd, setConfirmEnd] = useState(false);

  const clearMods = useCallback(() => {
    modsRef.current = { ctrl: false, alt: false };
    setMods(modsRef.current);
  }, []);

  /** Everything typed goes through here: latched modifiers apply once, the idle clock restarts. */
  const send = useCallback(
    (data: string) => {
      // Pasted text never takes a latched modifier (a pasted "c" must not become Ctrl+C); a key the modifier does not
      // change (Ctrl+1) leaves the latch for the next one.
      const out = pastingRef.current ? data : applyModifiers(data, modsRef.current);
      if (out !== data) clearMods();
      lastInputRef.current = Date.now();
      setWarning((w) => (w?.reason === "idle_timeout" ? null : w));
      sockRef.current?.input(out);
    },
    [clearMods],
  );

  useEffect(() => {
    const panel = panelRef.current!;
    const screen = screenRef.current!;
    const css = getComputedStyle(panel);
    const term = new Terminal({
      screenReaderMode: true,
      cursorBlink: !window.matchMedia?.("(prefers-reduced-motion: reduce)").matches,
      fontFamily: css.getPropertyValue("--font-mono").trim() || "monospace",
      fontSize: 14,
      scrollback: 5000,
      theme: themeFrom(panel),
    });
    const fit = new FitAddon();
    term.loadAddon(fit);
    const unadopt = openWithoutInlineStyles(screen, () => term.open(screen));
    styleCellsThroughCssom(term); // truecolor cells, before anything is written
    termRef.current = term;
    let lastEsc = -Infinity;
    term.attachCustomKeyEventHandler((e) => {
      if (e.type !== "keydown") return true;
      if (e.key === "Escape" && !e.ctrlKey && !e.altKey && !e.metaKey) {
        if (e.timeStamp - lastEsc < ESC_ESC_MS) {
          lastEsc = 0;
          term.blur();
          toolbarRef.current?.querySelector<HTMLElement>("button")?.focus();
          return false;
        }
        lastEsc = e.timeStamp;
      }
      // Ctrl+Shift+C copies the selection (Ctrl+C stays the shell's interrupt).
      if (e.ctrlKey && e.shiftKey && e.key.toLowerCase() === "c" && term.hasSelection()) {
        void navigator.clipboard?.writeText(term.getSelection());
        return false;
      }
      return true;
    });
    const fitNow = () => {
      try {
        fit.fit();
      } catch {
        // not laid out yet (hidden or zero size)
      }
    };
    fitNow();
    const subs = [term.onData(send), term.onResize(({ cols, rows }) => {
      lastInputRef.current = Date.now(); // a resize counts as activity on the runner
      sockRef.current?.resize(cols, rows);
    })];
    const ro = typeof ResizeObserver === "undefined" ? null : new ResizeObserver(fitNow);
    ro?.observe(screen);
    // The brand mono font changes the cell size once it has loaded.
    void document.fonts?.ready.then(fitNow);

    // Connect one tick later: React's StrictMode (dev) mounts effects twice, and a socket opened by the first mount
    // would use up the one-time step-up grant before the second one connects.
    let sock: TerminalSocket | null = null;
    const connect = setTimeout(() => {
      sock = new TerminalSocket(terminalURL(runnerId, term.cols, term.rows), {
        opened: (opened) => {
          lastInputRef.current = Date.now();
          setState({ phase: "open", opened, at: Date.now() });
          term.focus();
        },
        output: (data) => term.write(data),
        warning: setWarning,
        ended: (exit) => {
          setWarning(null);
          setState({ phase: "ended", exit });
          term.options.disableStdin = true;
          term.blur();
        },
      });
      sockRef.current = sock;
    }, 0);
    return () => {
      clearTimeout(connect);
      sock?.dispose();
      sockRef.current = null;
      ro?.disconnect();
      subs.forEach((s) => s.dispose());
      term.dispose();
      termRef.current = null;
      unadopt();
    };
  }, [runnerId, send]);

  const open = state.phase === "open";
  useEffect(() => {
    // KIN-275: the card may stand low on its tab, and the shell would open below the edge of the screen.
    if (open) panelRef.current?.scrollIntoView?.({ block: "nearest" });
  }, [open]);
  useEffect(() => {
    if (!open) return;
    const tick = () => setClockAt({ now: Date.now(), lastInput: lastInputRef.current });
    tick();
    const id = setInterval(tick, 1000);
    return () => clearInterval(id);
  }, [open]);

  function pressKey(id: ExtraKeyId) {
    if (id === "ctrl" || id === "alt") {
      const m = id as Modifier;
      modsRef.current = { ...modsRef.current, [m]: !modsRef.current[m] };
      setMods(modsRef.current);
    } else {
      send(keySequence(id, termRef.current?.modes.applicationCursorKeysMode ?? false));
    }
    termRef.current?.focus();
  }

  async function copy() {
    const term = termRef.current;
    if (!term?.hasSelection()) {
      notify(t("nothingSelected"));
      return;
    }
    try {
      await navigator.clipboard.writeText(term.getSelection());
      notify(t("copied"));
    } catch {
      notify(t("clipboardUnavailable"));
    }
  }

  async function paste() {
    try {
      const text = await navigator.clipboard.readText();
      if (text && termRef.current) {
        pastingRef.current = true; // xterm emits the paste through onData synchronously
        try {
          termRef.current.paste(text); // bracketed paste when the shell asked for it
        } finally {
          pastingRef.current = false;
        }
      }
    } catch {
      notify(t("clipboardUnavailable"));
    }
    termRef.current?.focus();
  }

  function reason(exit: ExitFrame): string {
    const key = `reasons.${exit.reason}`;
    return t(key as "reasons.closed", { defaultValue: "" }) || t("reasons.other", { reason: exit.reason });
  }

  let timer: string | null = null;
  if (state.phase === "open" && clockAt.now > 0) {
    const o = state.opened;
    const { now, lastInput } = clockAt;
    const idleLeft = o.idleTimeoutSeconds - (now - lastInput) / 1000;
    const maxEnd = Math.min(state.at + o.maxDurationSeconds * 1000, o.expiresAt * 1000 || Infinity);
    timer = t("timer", { idle: clock(idleLeft), max: clock((maxEnd - now) / 1000) });
  }

  return (
    <section className="terminal-panel" aria-labelledby={headingId} ref={panelRef}>
      <div className="terminal-head">
        <h3 id={headingId}>{t("screenLabel", { name: runnerName })}</h3>
        <p className="terminal-state" aria-live="polite">
          {state.phase === "connecting" && t("connecting")}
          {state.phase === "open" && t("connected")}
          {state.phase === "ended" && t("ended", { reason: reason(state.exit) })}
        </p>
      </div>
      <p className="warning terminal-warning">
        <strong>{tApp("terminal.warning")}</strong>
        {state.phase === "open" && state.opened.recording && <> {t("recorded")}</>}
      </p>
      {timer && (
        <p className="terminal-timer muted" role="timer">
          {timer}
        </p>
      )}
      {warning && (
        <p className="warning" role="alert">
          {warning.reason === "max_duration"
            ? t("warnMax", { seconds: warning.secondsLeft })
            : t("warnIdle", { seconds: warning.secondsLeft })}
        </p>
      )}
      <div className="toolbar terminal-toolbar" ref={toolbarRef}>
        {state.phase === "ended" ? (
          <>
            <Button variant="primary" onClick={onReconnect}>
              {t("reconnect")}
            </Button>
            <Button onClick={onClose}>{t("close")}</Button>
          </>
        ) : (
          <>
            <Button size="sm" onClick={() => void copy()}>
              {t("copy")}
            </Button>
            <Button size="sm" onClick={() => void paste()} disabled={!open}>
              {t("paste")}
            </Button>
            <Button size="sm" variant="danger" onClick={() => setConfirmEnd(true)} disabled={!open}>
              {t("end")}
            </Button>
          </>
        )}
      </div>
      {state.phase === "ended" && <p className="muted">{t("reconnectHint")}</p>}
      <p id={hintId} className="muted terminal-hint">
        {t("focusHint")}
      </p>
      <div className="terminal-screen" ref={screenRef} aria-describedby={hintId} />
      {state.phase !== "ended" && (
        <div className="extra-keys" role="toolbar" aria-label={t("extraKeys")}>
          {EXTRA_KEYS.map((k) => {
            const modifier = k.id === "ctrl" || k.id === "alt";
            return (
              <button
                key={k.id}
                type="button"
                className="button button-sm extra-key"
                aria-label={t(`keys.${k.id}`)}
                aria-pressed={modifier ? mods[k.id as Modifier] : undefined}
                disabled={!open}
                // Keep focus (and the phone's keyboard) in the terminal while tapping a key.
                onPointerDown={(e) => e.preventDefault()}
                onClick={() => pressKey(k.id)}
              >
                {k.label}
              </button>
            );
          })}
        </div>
      )}
      {confirmEnd && (
        <ConfirmDialog
          title={t("endTitle")}
          text={t("endText", { name: runnerName })}
          confirmLabel={t("end")}
          cancelLabel={tApp("users.cancel")}
          onConfirm={() => {
            setConfirmEnd(false);
            sockRef.current?.close();
          }}
          onCancel={() => setConfirmEnd(false)}
        />
      )}
    </section>
  );
}

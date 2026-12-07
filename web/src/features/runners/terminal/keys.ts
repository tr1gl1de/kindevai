/**
 * The extra keys row of the runner terminal (KIN-140): keys a phone keyboard or the Telegram Mini App lacks. Every
 * sequence is what xterm.js itself sends for the key, so shells and full-screen programs see no difference.
 */
export type ExtraKeyId = "esc" | "tab" | "ctrl" | "alt" | "up" | "down" | "left" | "right" | "pipe" | "tilde" | "slash" | "dash";

/** Ctrl and Alt are sticky modifiers: they apply to the next key, from this row or the on-screen keyboard. */
export const MODIFIERS = ["ctrl", "alt"] as const;
export type Modifier = (typeof MODIFIERS)[number];

/** label: what the key shows; the accessible names live in the i18n catalogue (terminal.keys.<id>). */
export const EXTRA_KEYS: readonly { id: ExtraKeyId; label: string }[] = [
  { id: "esc", label: "Esc" },
  { id: "tab", label: "Tab" },
  { id: "ctrl", label: "Ctrl" },
  { id: "alt", label: "Alt" },
  { id: "up", label: "↑" },
  { id: "down", label: "↓" },
  { id: "left", label: "←" },
  { id: "right", label: "→" },
  { id: "pipe", label: "|" },
  { id: "tilde", label: "~" },
  { id: "slash", label: "/" },
  { id: "dash", label: "-" },
];

const ARROWS = { up: "A", down: "B", right: "C", left: "D" } as const;
const PLAIN: Partial<Record<ExtraKeyId, string>> = { esc: "\x1b", tab: "\t", pipe: "|", tilde: "~", slash: "/", dash: "-" };

/** The bytes of a non-modifier key; arrows follow the terminal's cursor key mode (DECCKM, used by vim and less). */
export function keySequence(id: Exclude<ExtraKeyId, Modifier>, applicationCursor: boolean): string {
  if (id in ARROWS) return (applicationCursor ? "\x1bO" : "\x1b[") + ARROWS[id as keyof typeof ARROWS];
  return PLAIN[id] ?? "";
}

/** The final letter of an arrow key's sequence (ESC [ A or ESC O A), or "" for anything else. */
function arrowLetter(data: string): string {
  return data.length === 3 && data[0] === "\x1b" && (data[1] === "[" || data[1] === "O") && "ABCD".includes(data[2]!) ? data[2]! : "";
}

/**
 * Applies latched modifiers to one key's input. Ctrl turns a character into its control code (Ctrl+C → 0x03),
 * Alt prefixes Esc (meta), arrows get the xterm modifier parameter (Ctrl+↑ → ESC[1;5A). Longer input (paste) and
 * characters without a control code pass through unchanged.
 */
export function applyModifiers(data: string, mods: { ctrl: boolean; alt: boolean }): string {
  if (!mods.ctrl && !mods.alt) return data;
  const arrow = arrowLetter(data);
  if (arrow) return `\x1b[1;${1 + (mods.alt ? 2 : 0) + (mods.ctrl ? 4 : 0)}${arrow}`;
  if ([...data].length !== 1) return data;
  let out = data;
  if (mods.ctrl) out = control(data);
  return mods.alt ? "\x1b" + out : out;
}

function control(ch: string): string {
  if (ch === "?") return "\x7f";
  if (ch === " ") return "\x00";
  const c = ch.toUpperCase().charCodeAt(0);
  if (c >= 0x40 && c <= 0x5f) return String.fromCharCode(c & 0x1f); // @ A–Z [ \ ] ^ _
  return ch;
}

import { describe, expect, it } from "vitest";
import { EXTRA_KEYS, applyModifiers, keySequence } from "./keys";

// AC (KIN-140): the extra keys row sends the right sequences — the ones xterm itself sends for these keys.
describe("extra keys", () => {
  it("lists Esc, Tab, Ctrl, Alt, the arrows, |, ~, / and - in that order", () => {
    expect(EXTRA_KEYS.map((k) => k.id)).toEqual(["esc", "tab", "ctrl", "alt", "up", "down", "left", "right", "pipe", "tilde", "slash", "dash"]);
  });

  it("maps keys to terminal sequences", () => {
    expect(keySequence("esc", false)).toBe("\x1b");
    expect(keySequence("tab", false)).toBe("\t");
    expect(keySequence("pipe", false)).toBe("|");
    expect(keySequence("tilde", false)).toBe("~");
    expect(keySequence("slash", false)).toBe("/");
    expect(keySequence("dash", false)).toBe("-");
  });

  it("sends arrows in normal and application cursor mode", () => {
    expect(["up", "down", "right", "left"].map((k) => keySequence(k as "up", false))).toEqual(["\x1b[A", "\x1b[B", "\x1b[C", "\x1b[D"]);
    expect(keySequence("up", true)).toBe("\x1bOA"); // vim, less, readline in DECCKM
    expect(keySequence("left", true)).toBe("\x1bOD");
  });

  it("turns a character into its control code with Ctrl", () => {
    expect(applyModifiers("c", { ctrl: true, alt: false })).toBe("\x03");
    expect(applyModifiers("C", { ctrl: true, alt: false })).toBe("\x03");
    expect(applyModifiers("d", { ctrl: true, alt: false })).toBe("\x04");
    expect(applyModifiers("[", { ctrl: true, alt: false })).toBe("\x1b");
    expect(applyModifiers(" ", { ctrl: true, alt: false })).toBe("\x00");
    expect(applyModifiers("?", { ctrl: true, alt: false })).toBe("\x7f");
    expect(applyModifiers("1", { ctrl: true, alt: false })).toBe("1"); // no control code: sent as is
  });

  it("prefixes Esc for Alt and combines both", () => {
    expect(applyModifiers("b", { ctrl: false, alt: true })).toBe("\x1bb");
    expect(applyModifiers("x", { ctrl: true, alt: true })).toBe("\x1b\x18");
  });

  it("adds the xterm modifier parameter to arrows", () => {
    expect(applyModifiers("\x1b[A", { ctrl: true, alt: false })).toBe("\x1b[1;5A");
    expect(applyModifiers("\x1bOD", { ctrl: false, alt: true })).toBe("\x1b[1;3D");
    expect(applyModifiers("\x1b[C", { ctrl: true, alt: true })).toBe("\x1b[1;7C");
  });

  it("leaves text without modifiers and pasted text untouched", () => {
    expect(applyModifiers("ls -la", { ctrl: false, alt: false })).toBe("ls -la");
    expect(applyModifiers("ls -la", { ctrl: true, alt: false })).toBe("ls -la");
  });
});

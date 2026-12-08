import { describe, expect, it } from "vitest";
import { resources } from "./resources";

/** Every leaf of a catalogue as [dotted key, text]. */
function leaves(obj: object, prefix = ""): [string, string][] {
  return Object.entries(obj).flatMap(([k, v]): [string, string][] =>
    typeof v === "object" && v !== null ? leaves(v as object, `${prefix}${k}.`) : [[`${prefix}${k}`, String(v)]],
  );
}

/**
 * KIN-165: Latin words the Russian catalogue may use as they are — product, service and CLI names, abbreviations,
 * git branch names and keyboard keys. Anything else is jargon to translate (glossary: KB KIN-A-25, section KIN-165).
 * Code, commands, file names, flags and other products' own English labels go in «quotes» (or are recognised below).
 */
const ALLOWED_LATIN = new Set([
  // product and service names
  "Kindevai", "Kibi", "YouTrack", "Telegram", "Mini", "App", "GitHub", "BotFather", "Claude", "Code", "Codex", "Docker",
  "Caddy", "Windows", "WSL2", "macOS", "Linux", "iPhone", "Android", "Markdown", "asciicast",
  // abbreviations and formats
  "CLI", "CI", "PR", "IP", "IPv4", "IPv6", "URL", "ID", "API", "HTTP", "HTTPS", "DNS", "TLS", "JSON", "PDF",
  "CSV", "CIDR", "PIN", "UI", "README", "SHA-256", "Ed25519", "L1", "L2", "L3", "L2/L3", "I/O", "PEM", "POST",
  // git branch names and keyboard keys
  "main", "master", "dev", "Ctrl", "Cmd", "Enter", "Esc",
]);

/** Strips what is not prose: placeholders, markup, «quoted Latin», URLs, hosts, paths, flags, issue ids, markers. */
function prose(text: string): string {
  return text
    .replace(/\{\{[^}]*\}\}/g, " ")
    .replace(/<[^>]*>/g, " ")
    .replace(/«[^«»А-Яа-яЁё]*»/g, " ")
    .replace(/\bhttps?:\/\/\S+/g, " ")
    .replace(/(?:^|\s)--[a-z][\w-]*/g, " ")
    .replace(/(?:^|\s)\/[a-z][\w/-]*/g, " ")
    .replace(/\b[a-z0-9]+(?:[-_/.][a-z0-9]+)+\b/g, " ")
    .replace(/\b[A-Z]+-\d+\b/g, " ")
    .replace(/\b[A-Z]+(?:_[A-Z]+)+\b/g, " ");
}

function latinWords(text: string): string[] {
  return (prose(text).match(/[A-Za-z][A-Za-z0-9/-]*[A-Za-z0-9]|[A-Za-z]/g) ?? []).filter((w) => !ALLOWED_LATIN.has(w));
}

describe("catalogue copy (KIN-165)", () => {
  it("has no English jargon in Russian outside the allowlist", () => {
    const found = leaves(resources.ru.translation)
      .map(([key, text]) => [key, latinWords(text).join(" ")])
      .filter(([, words]) => words !== "");
    expect(found).toEqual([]);
  });

  it.each(["en", "ru"] as const)("%s has no leading, trailing or double spaces", (lng) => {
    const bad = leaves(resources[lng].translation)
      .filter(([, text]) => text !== text.trim() || / {2}/.test(text))
      .map(([key]) => key);
    expect(bad).toEqual([]);
  });

  it("gives every Russian plural all of one, few, many and other", () => {
    const keys = new Set(leaves(resources.ru.translation).map(([k]) => k));
    const stems = [...keys].filter((k) => k.endsWith("_one")).map((k) => k.slice(0, -"_one".length));
    const missing = stems.flatMap((s) =>
      ["one", "few", "many", "other"].filter((f) => !keys.has(`${s}_${f}`)).map((f) => `${s}_${f}`),
    );
    expect(missing).toEqual([]);
  });
});

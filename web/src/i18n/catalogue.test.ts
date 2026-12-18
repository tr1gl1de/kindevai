import { describe, expect, it } from "vitest";
import { createI18n } from ".";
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
 * Code and commands go in «quotes» (anything quoted that is not a single word); other products' own English labels
 * too, as long as they are not glossary terms (JARGON).
 */
const ALLOWED_LATIN = new Set([
  // product and service names
  "Kindevai", "Kibi", "YouTrack", "Telegram", "Mini", "App", "GitHub", "Actions", "BotFather", "Claude", "Code", "Codex", "Docker",
  "Caddy", "Windows", "WSL2", "macOS", "Linux", "iPhone", "Android", "ChatGPT", "Markdown", "asciicast",
  // abbreviations and formats
  "CLI", "CI", "CPU", "PR", "IP", "IPv4", "IPv6", "VPN", "URL", "ID", "API", "HTTP", "HTTPS", "DNS", "TLS", "JSON", "PDF",
  "CSV", "CIDR", "PATH", "PIN", "UI", "README", "SHA-256", "Ed25519", "L0", "L1", "L2", "L3", "L2/L3", "I/O", "PEM", "POST",
  // KIN-218: servers — hardware and remote-access abbreviations, systems and command names (commands «quoted»)
  "CPU", "SSH", "OpenSSH", "Ubuntu", "Debian", "Actions", "arm64", "v2", "sudo", "root", "systemd", "apt", "curl", "cgroup",
  // git branch names and keyboard keys
  "main", "master", "dev", "Ctrl", "Cmd", "Enter", "Esc", "Alt", "Shift", // key names, as printed on the keys
  // single-word values and labels of other products, always «quoted» in the text
  "bot", "localhost", "kindevai", "KIN", "Contents", "Checks", "Metadata", "Administration", "Workflows", "Push",
  "ruleset",
]);

/** Strips what is not prose: placeholders, markup, «quoted Latin», URLs, hosts, paths, flags, issue ids, markers. */
function prose(text: string): string {
  return text
    .replace(/\{\{[^}]*\}\}/g, " ")
    .replace(/<[^>]*>/g, " ")
    .replace(/«(?=[^«»]*[^A-Za-z«»])[^«»А-Яа-яЁё]*»/g, " ")
    .replace(/\bhttps?:\/\/\S+/g, " ")
    .replace(/(?:^|\s)--[a-z][\w-]*/g, " ")
    .replace(/(?:^|\s)\/[a-z][\w/-]*/g, " ")
    .replace(/\b[\w-]*[/.][\w./-]*\w/g, " ")
    .replace(/\b\w*_\w*\b/g, " ")
    .replace(/\b[A-Z]+-\d+\b/g, " ")
    .replace(/\b[A-Z]+(?:_[A-Z]+)+\b/g, " ");
}

/**
 * Glossary terms that must be translated wherever they appear in Russian — quoted, hyphenated or in any case
 * (KB KIN-A-25, KIN-165).
 */
const JARGON = /\b(?:heartbeats?|egress|fail-?closed|runners?|webhooks?|passkeys?|worktrees?|slug|mock|control plane|owner|approvals?|alerts?|spool|resolver|endpoint|merge|scope|sandbox|critical)\b/i;

function latinWords(text: string): string[] {
  const p = prose(text);
  if (JARGON.test(p)) return [p.match(JARGON)![0]];
  return (p.match(/[A-Za-z][A-Za-z0-9/-]*[A-Za-z0-9]|[A-Za-z]/g) ?? []).filter((w) => !ALLOWED_LATIN.has(w));
}

describe("catalogue copy (KIN-165)", () => {
  it("catches jargon even when quoted, hyphenated or capitalised", () => {
    for (const bad of ["Последний heartbeat", "«webhook»", "режим fail-closed", "Strict Egress", "Лимит Owner'а", "Code review"]) {
      expect([bad, latinWords(bad).length > 0]).toEqual([bad, true]);
    }
    expect(latinWords("Вставьте «ai-platform setup-token» и откройте https://example.com, ветка main")).toEqual([]);
  });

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
    // A stem is a plural when at least two of its forms exist (single keys like kind_other are plain keys).
    const forms = ["zero", "one", "two", "few", "many", "other"];
    const count = new Map<string, number>();
    for (const k of keys) {
      const [, stem = "", form = ""] = /^(.*)_([a-z]+)$/.exec(k) ?? [];
      if (forms.includes(form)) count.set(stem, (count.get(stem) ?? 0) + 1);
    }
    const stems = [...count].filter(([, n]) => n >= 2).map(([stem]) => stem);
    const missing = stems.flatMap((s) =>
      ["one", "few", "many", "other"].filter((f) => !keys.has(`${s}_${f}`)).map((f) => `${s}_${f}`),
    );
    expect(missing).toEqual([]);
  });

  it("picks the right Russian form for 1, 2, 5, 11 and 21", async () => {
    const i18n = await createI18n({ lng: "ru" });
    const days = [1, 2, 5, 11, 21].map((count) => i18n.t("overview.days", { count }));
    expect(days).toEqual(["1 день", "2 дня", "5 дней", "11 дней", "21 день"]);
  });
});

// KIN-358: the field-specific "required" messages.
describe("form.enter messages (KIN-358)", () => {
  const enter = (r: object) => Object.keys((r as { form: { enter: object } }).form.enter).sort();

  it("EN and RU have the same form.enter keys", () => {
    expect(enter(resources.ru.translation)).toEqual(enter(resources.en.translation));
  });

  it("every form.enter key a feature names exists", async () => {
    const files = import.meta.glob("../features/**/*.{ts,tsx}", { query: "?raw", import: "default", eager: true }) as Record<string, string>;
    const known = new Set(enter(resources.en.translation));
    const used = Object.entries(files)
      .filter(([f]) => !/\.test\./.test(f))
      .flatMap(([, src]) => [...src.matchAll(/form\.enter\.([A-Za-z]+)/g)].map((m) => m[1]!));
    expect(used.length).toBeGreaterThan(10);
    expect(used.filter((k) => !known.has(k))).toEqual([]);
  });
});

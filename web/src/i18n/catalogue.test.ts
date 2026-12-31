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
  "Caddy", "MCP", "Streamable", "Windows", "WSL2", "macOS", "Linux", "iPhone", "Android", "ChatGPT", "Markdown", "asciicast",
  // abbreviations and formats
  "CLI", "CI", "CPU", "MCP", "PR", "IP", "IPv4", "IPv6", "VPN", "URL", "ID", "API", "HTTP", "HTTPS", "DNS", "TLS", "JSON", "PDF",
  "CSV", "CIDR", "PATH", "PIN", "UI", "README", "SHA-256", "Ed25519", "L0", "L1", "L2", "L3", "L2/L3", "I/O", "PEM", "POST",
  // KIN-218: servers — hardware and remote-access abbreviations, systems and command names (commands «quoted»)
  "CPU", "SSH", "OpenSSH", "Ubuntu", "Debian", "Actions", "arm64", "v2", "sudo", "root", "systemd", "apt", "curl", "cgroup",
  // development kits a machine finds and installs: the abbreviation developers use in Russian, and the kit's own name
  "SDK", "Go",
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

/**
 * KIN-590: one word for one thing (glossary: KB KIN-A-25). Words the owner no longer sees, with what to write instead.
 * Commands, flags, file names and the labels GitHub itself shows are not prose and are taken out first.
 */
const FORBIDDEN: Record<"en" | "ru", [RegExp, string][]> = {
  en: [
    [/(?<!GitHub(?: Actions)? )\brunners?\b/i, "machine, or the Kindevai program on it; “GitHub runner” for GitHub's own"],
    [/\bCLIs?\b/, "AI program"],
    [/\brevisions?\b/i, "version of the plan"],
    [/\b(?:red|green) CI\b|\bCI (?:is|was|turned) (?:red|green)\b/i, "CI failed / passed"],
    [/\bcontrol plane\b/i, "panel"],
    [/\bsetup (?:guide|wizard)\b/i, "step-by-step setup"],
    [/\b[Tt]he AI\b(?! (?:program|provider|account|service|limit|subscription))/, "the agent"],
    [/\bPRs?\b(?! #)/, "pull request"],
  ],
  ru: [
    [/раннер(?!\S* GitHub)/i, "машина или программа Kindevai на ней; «раннер GitHub» — только у GitHub"],
    [/(?<![а-яё])нод(?:а|ы|е|у|ой|ах|ам|ами)?(?![а-яё])/i, "машина"],
    [/\bCLI\b/, "программа ИИ"],
    [/ревизи/i, "версия плана"],
    [/блокер/i, "задержка"],
    [/(?:красн|зел[её]н)\S* CI|CI \S*\s?(?:красн|зел[её]н|упал)/i, "CI прошёл / не прошёл"],
    [/(?<![а-яё])(?:с?мер[дж]ж|влит|влив)/i, "слить, слияние"],
    [/мастер\S* настройки/i, "настройка по шагам"],
    [/(?<!Mini )\bApp\b(?! ID)/, "приложение GitHub"],
    [/\bPRs?\b(?! #)/, "пул-реквест"],
  ],
};

/** Text without commands, paths, flags, placeholders and «quoted Latin» (other products' own labels). */
const said = (text: string) =>
  text
    .replace(/\{\{[^}]*\}\}/g, "X")
    .replace(/«[^«»А-Яа-яЁё]*»|“ai-[^”]*”/g, " ")
    .replace(/(?:~\/|\/)?[\w.]*[-/.][\w./-]*\w/g, (m) => (/^(?:[A-Za-z]+-[a-z-]+|[A-Za-z]+\/[A-Za-z]+)$/.test(m) && !/^ai-/.test(m) ? m : " "));

const forbidden = (lng: "en" | "ru", text: string) => FORBIDDEN[lng].filter(([word]) => word.test(said(text))).map(([, better]) => better);

/** What the guard must not trip over, each with its reason. */
const EXCEPTIONS: Record<string, string> = {
  "runners.seededReposNone": "a command: ai-runner run",
  "blockers.restartByHand": "a command: ai-runner run",
};

describe("one word for one thing (KIN-590)", () => {
  it("knows a forbidden word in any form, and leaves commands and GitHub's own runners alone", () => {
    for (const bad of ["Раннер не в сети", "на раннере", "Ревизия 2", "2 блокера", "CI красный", "Выберите CLI", "Открыть PR", "Проверить App", "на ноде"]) {
      expect([bad, forbidden("ru", bad).length]).toEqual([bad, 1]);
    }
    for (const bad of ["The runner is offline", "Approve revision 2", "Pick an AI CLI", "The AI is answering", "CI is red", "Open PR"]) {
      expect([bad, forbidden("en", bad).length]).toEqual([bad, 1]);
    }
    for (const good of ["Раннеры GitHub", "Выполните «ai-runner update»", "Введите App ID", "Telegram Mini App", "PR #{{n}}", "сноды нет"]) {
      expect([good, forbidden("ru", good)]).toEqual([good, []]);
    }
    expect(forbidden("en", "GitHub runners: use ~/.local/bin/ai-runner and --runner-output-limit-mb")).toEqual([]);
  });

  it.each(["en", "ru"] as const)("%s uses the words of the glossary", (lng) => {
    const found = leaves(resources[lng].translation)
      // The page and the texts of GitHub's own runners: there “runner” can mean nothing else.
      .filter(([key]) => !(/^gh[A-Z]|^audit\.kinds\.ghrunner_|^github/.test(key) && lng === "en") && !/^gh[A-Z]/.test(key) && !(key in EXCEPTIONS))
      .flatMap(([key, text]) => forbidden(lng, text).map((better) => `${key}: ${text} → ${better}`));
    expect(found).toEqual([]);
  });

  it("has no text that nothing shows", () => {
    const files = import.meta.glob("../**/*.{ts,tsx}", { query: "?raw", import: "default", eager: true }) as Record<string, string>;
    const sources = Object.entries(files).filter(([f]) => !/\.test\.|\/locales\//.test(f)).map(([, text]) => text);
    const src = sources.join("\n");
    const perFile = sources.map((text) => ({ text, words: new Set(text.match(/[A-Za-z][\w.-]*/g)) }));
    // Keys put together from parts: `tasks.owner_${state}`, "blockers.kind_" + kind. A template names its namespace:
    // one without (`c${n}`) would stand for every key that starts with its letters.
    const esc = (x: string) => x.replace(/[.*+?^$()[\]{}|\\]/g, "\\$&");
    const built = [
      ...[...src.matchAll(/`([a-zA-Z]\w*\.[\w.]*\$\{[^`]*)`/g)].map((m) => m[1]!.split(/\$\{[^}]*\}+/).map(esc).join("[\\w.-]+")),
      ...[...src.matchAll(/"([a-zA-Z]\w*\.[\w.]*[_.])"/g)].map((m) => `${esc(m[1]!)}.*`),
    ];
    const pattern = new RegExp(`^(?:${[...new Set(built)].join("|")})$`);
    // Used: the whole key is written or built; or one file has both its end as a literal ("x" kept in a table) and its
    // beginning (the namespace the table is read under). A common word somewhere else is no use of a key.
    const used = (key: string) =>
      pattern.test(key) || perFile.some((f) => f.words.has(key)) || key.split(".").some((_, i, all) => {
        if (i === 0) return false;
        const head = new RegExp(`["'\`]${esc(all.slice(0, i).join("."))}(?!\\w)`);
        const tail = new RegExp(`["'\`](?:[\\w.]*\\.)?${esc(all.slice(i).join("."))}["'\`]`);
        return perFile.some((f) => tail.test(f.text) && head.test(f.text));
      });
    const orphans = leaves(resources.en.translation)
      // "_other" is a plural form or a value of its own (`queues.wait_other`): either reading may be the used one.
      .filter(([key]) => !used(key) && !used(key.replace(/_(?:zero|one|two|few|many|other)$/, "")))
      .map(([key]) => key);
    expect(orphans).toEqual([]);
  });
});

describe("placeholders (KIN-635)", () => {
  /** The {{variables}} of every text, plural forms taken together: one form may leave the number to the words. */
  const variables = (lng: "en" | "ru") => {
    const found = new Map<string, Set<string>>();
    for (const [key, text] of leaves(resources[lng].translation)) {
      const stem = key.replace(/_(?:zero|one|two|few|many|other)$/, "");
      const set = found.get(stem) ?? new Set<string>();
      for (const m of text.matchAll(/\{\{\s*-?\s*([\w.]+)[^}]*\}\}/g)) set.add(m[1]!);
      found.set(stem, set);
    }
    return new Map([...found].map(([k, v]) => [k, [...v].sort().join(" ")]));
  };

  it("fills the same variables into the English and the Russian text", () => {
    const ru = variables("ru");
    const differ = [...variables("en")].filter(([key, vars]) => ru.get(key) !== vars).map(([key, vars]) => `${key}: en [${vars}] ru [${ru.get(key)}]`);
    expect(differ).toEqual([]);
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

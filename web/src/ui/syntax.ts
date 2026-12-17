import type { Root } from "hast";
import type { LanguageFn } from "highlight.js";

/*
 * Syntax colours for the agent's code blocks (KIN-483), by lowlight (highlight.js grammars → a tree of spans, never
 * HTML). The code is untrusted, so the highlighter is bounded and kept off the first visit:
 *  - the engine and each language are loaded on first use, each its own chunk (not in the startup bundle);
 *  - only blocks up to MAX_HIGHLIGHT_CHARS and MAX_HIGHLIGHT_LINES, with no line over MAX_HIGHLIGHT_LINE and no run of
 *    word characters (or of one character) over MAX_HIGHLIGHT_RUN, are coloured; others stay plain text. Several grammars
 *    are quadratic on long runs (review of KIN-483: java 1.3 s on 20 000 characters); within these budgets every
 *    grammar stays fast (syntax.test.ts times the worst allowed input of each);
 *  - only the languages below are known: an unknown name is plain text (no auto-detection, which runs every grammar).
 * Token classes come without a prefix; ui/CodeBlock draws them as "tok-<kind>" (styles/chat.css colours them).
 */
export const MAX_HIGHLIGHT_CHARS = 20_000;
export const MAX_HIGHLIGHT_LINES = 1_000;
/** Some grammars (java, ini, typescript…) are quadratic on long lines and long runs: a block with one stays plain. */
export const MAX_HIGHLIGHT_LINE = 1_000;
export const MAX_HIGHLIGHT_RUN = 200;
/** Code longer than this many lines is folded under "Show all N lines" (CodeBlock). */
export const FOLD_LINES = 24;

type Grammar = () => Promise<{ default: LanguageFn }>;

const GRAMMARS: Record<string, Grammar> = {
  bash: () => import("highlight.js/lib/languages/bash"),
  c: () => import("highlight.js/lib/languages/c"),
  cpp: () => import("highlight.js/lib/languages/cpp"),
  csharp: () => import("highlight.js/lib/languages/csharp"),
  css: () => import("highlight.js/lib/languages/css"),
  diff: () => import("highlight.js/lib/languages/diff"),
  dockerfile: () => import("highlight.js/lib/languages/dockerfile"),
  go: () => import("highlight.js/lib/languages/go"),
  graphql: () => import("highlight.js/lib/languages/graphql"),
  ini: () => import("highlight.js/lib/languages/ini"),
  java: () => import("highlight.js/lib/languages/java"),
  javascript: () => import("highlight.js/lib/languages/javascript"),
  json: () => import("highlight.js/lib/languages/json"),
  kotlin: () => import("highlight.js/lib/languages/kotlin"),
  makefile: () => import("highlight.js/lib/languages/makefile"),
  markdown: () => import("highlight.js/lib/languages/markdown"),
  nginx: () => import("highlight.js/lib/languages/nginx"),
  php: () => import("highlight.js/lib/languages/php"),
  protobuf: () => import("highlight.js/lib/languages/protobuf"),
  python: () => import("highlight.js/lib/languages/python"),
  ruby: () => import("highlight.js/lib/languages/ruby"),
  rust: () => import("highlight.js/lib/languages/rust"),
  scss: () => import("highlight.js/lib/languages/scss"),
  shell: () => import("highlight.js/lib/languages/shell"),
  sql: () => import("highlight.js/lib/languages/sql"),
  swift: () => import("highlight.js/lib/languages/swift"),
  typescript: () => import("highlight.js/lib/languages/typescript"),
  xml: () => import("highlight.js/lib/languages/xml"),
  yaml: () => import("highlight.js/lib/languages/yaml"),
};

const ALIASES: Record<string, string> = {
  sh: "bash", zsh: "bash", console: "shell",
  "c++": "cpp", h: "c", hpp: "cpp", cs: "csharp",
  patch: "diff", docker: "dockerfile", golang: "go", gql: "graphql", toml: "ini",
  js: "javascript", jsx: "javascript", mjs: "javascript", cjs: "javascript",
  ts: "typescript", tsx: "typescript", mts: "typescript",
  kt: "kotlin", make: "makefile", mk: "makefile", md: "markdown", proto: "protobuf", py: "python", rb: "ruby", rs: "rust",
  html: "xml", svg: "xml", xhtml: "xml", yml: "yaml",
};

/** The grammar of a fence's language name, or undefined when it is not one we colour. */
export function grammarOf(language: string | undefined): string | undefined {
  if (!language) return undefined;
  const name = language.toLowerCase();
  const key = Object.hasOwn(ALIASES, name) ? ALIASES[name]! : name;
  return Object.hasOwn(GRAMMARS, key) ? key : undefined;
}

/** A block that streams in is coloured again at most this often. */
export const HIGHLIGHT_THROTTLE_MS = 120;

/**
 * How long to wait before the next pass of a block that changed: at least the throttle after the last pass began, and
 * four times as long as that pass took, so colouring a block that streams in keeps the main thread at most a fifth busy.
 */
export function nextHighlightDelay(sinceLast: number, lastMs: number): number {
  return Math.max(0, Math.max(HIGHLIGHT_THROTTLE_MS, lastMs * 4) - sinceLast);
}

/** The grammars, by name (syntax.test.ts times each). */
export const GRAMMAR_NAMES = Object.keys(GRAMMARS);

const isWord = (c: number) => (c >= 48 && c <= 57) || (c >= 65 && c <= 90) || (c >= 97 && c <= 122) || c === 95 || c > 127;

/** Whether the block is within the budgets, and its language known, to be coloured. One linear pass. */
export function canHighlight(code: string, language: string | undefined): boolean {
  if (!grammarOf(language) || code.length > MAX_HIGHLIGHT_CHARS) return false;
  let lines = 1;
  let line = 0;
  let word = 0;
  let same = 0;
  let prev = -1;
  for (let i = 0; i < code.length; i++) {
    const c = code.charCodeAt(i);
    if (c === 10) {
      if (++lines > MAX_HIGHLIGHT_LINES) return false;
      line = word = same = 0;
      prev = -1;
      continue;
    }
    line++;
    word = isWord(c) ? word + 1 : 0;
    same = c === prev ? same + 1 : 1;
    prev = c;
    if (line > MAX_HIGHLIGHT_LINE || word > MAX_HIGHLIGHT_RUN || same > MAX_HIGHLIGHT_RUN) return false;
  }
  return true;
}

/** A load done once and kept; a failed one (a chunk that did not load, offline) is tried again on the next call. */
export function retrying<T>(load: () => Promise<T>): () => Promise<T> {
  let pending: Promise<T> | undefined;
  return () => {
    if (!pending) {
      const p = load();
      pending = p;
      p.catch(() => {
        if (pending === p) pending = undefined;
      });
    }
    return pending;
  };
}

const engine = retrying(async () => (await import("lowlight")).createLowlight());
type Engine = Awaited<ReturnType<typeof engine>>;
const registered = new Map<string, () => Promise<void>>();

async function ready(grammar: string): Promise<Engine> {
  const low = await engine();
  let load = registered.get(grammar);
  if (!load) {
    load = retrying(() => GRAMMARS[grammar]!().then((m) => low.register(grammar, m.default)));
    registered.set(grammar, load);
  }
  await load();
  return low;
}

/** The coloured tree of a block, or undefined when it is not coloured (over the budgets, unknown, failed to load). */
export async function highlight(code: string, language: string | undefined): Promise<Root | undefined> {
  const grammar = grammarOf(language);
  if (!grammar || !canHighlight(code, language)) return undefined;
  try {
    const low = await ready(grammar);
    return low.highlight(grammar, code, { prefix: "" });
  } catch {
    return undefined;
  }
}

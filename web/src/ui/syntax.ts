import type { Root } from "hast";
import type { LanguageFn } from "highlight.js";

/*
 * Syntax colours for the agent's code blocks (KIN-483), by lowlight (highlight.js grammars → a tree of spans, never
 * HTML). The code is untrusted, so the highlighter is bounded and kept off the first visit:
 *  - the engine and each language are loaded on first use, each its own chunk (not in the startup bundle);
 *  - only blocks up to MAX_HIGHLIGHT_CHARS and MAX_HIGHLIGHT_LINES are coloured, larger ones stay plain text: the grammars'
 *    regular expressions then run on a few kB at most and never hold the main thread;
 *  - only the languages below are known: an unknown name is plain text (no auto-detection, which runs every grammar).
 * Token classes come without a prefix; ui/CodeBlock draws them as "tok-<kind>" (styles/chat.css colours them).
 */
export const MAX_HIGHLIGHT_CHARS = 20_000;
export const MAX_HIGHLIGHT_LINES = 1_000;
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

/** Whether the block is small enough, and its language known, to be coloured. Linear: one pass to count lines. */
export function canHighlight(code: string, language: string | undefined): boolean {
  if (!grammarOf(language) || code.length > MAX_HIGHLIGHT_CHARS) return false;
  let lines = 1;
  for (let i = code.indexOf("\n"); i >= 0; i = code.indexOf("\n", i + 1)) if (++lines > MAX_HIGHLIGHT_LINES) return false;
  return true;
}

type Engine = Awaited<ReturnType<typeof createEngine>>;
const createEngine = async () => (await import("lowlight")).createLowlight();
let engine: Promise<Engine> | undefined;
const registered = new Map<string, Promise<void>>();

async function ready(grammar: string): Promise<Engine> {
  engine ??= createEngine();
  const low = await engine;
  let done = registered.get(grammar);
  if (!done) {
    done = GRAMMARS[grammar]!().then((m) => low.register(grammar, m.default));
    registered.set(grammar, done);
    // A chunk that failed to load (offline) is tried again next time.
    done.catch(() => registered.delete(grammar));
  }
  await done;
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

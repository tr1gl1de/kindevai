/*
 * Budgets for untrusted Markdown (KIN-410). The parser's inline and container handling is quadratic or recursive in the
 * worst case ("*a" x 50000 takes minutes, "> " x 50000 overflows the stack), so the text is bounded before it is parsed:
 *  - a text over MAX_CHARS, or with too many emphasis/link/code delimiters outside fenced code, is shown as plain text;
 *  - a line over MAX_LINE has its punctuation escaped, so it reads as text;
 *  - a line keeps at most MAX_NESTING list/quote markers and MAX_INDENT columns of indentation;
 *  - fenced code is never changed (it is shown, and copied, as written).
 * Every scan is linear: no nested quantifiers.
 */
export const MAX_CHARS = 100_000;
export const MAX_LINE = 2_000;
export const MAX_DELIMITERS = 3_000;
const MAX_NESTING = 8;
const MAX_INDENT = 64;

// One container marker: a bullet or number followed by space/tab/end, or ">" (a space after it is optional).
const MARKER = /[ \t]*(?:[-*+](?=[ \t]|$)|\d{1,9}[.)](?=[ \t]|$)|>)[ \t]?/y;
const FENCE = /^ {0,3}(`{3,}|~{3,})(.*)$/;
const DELIMITER = /[*_`[\]~]/g;

/** At most MAX_NESTING leading markers; the ones after them are dropped (their text stays). */
function limitMarkers(line: string): string {
  let at = 0;
  let count = 0;
  let keepEnd = 0;
  for (;;) {
    MARKER.lastIndex = at;
    const m = MARKER.exec(line);
    if (!m) break;
    count++;
    at = MARKER.lastIndex;
    if (count === MAX_NESTING) keepEnd = at;
  }
  return count > MAX_NESTING ? line.slice(0, keepEnd) + line.slice(at) : line;
}

function limitIndent(line: string): string {
  let i = 0;
  while (i < line.length && (line[i] === " " || line[i] === "\t")) i++;
  return i > MAX_INDENT ? " ".repeat(MAX_INDENT) + line.slice(i) : line;
}

/** A line shown as text: every ASCII punctuation mark is escaped, which Markdown reads as the literal character. */
const asText = (line: string) => line.replace(/[!-/:-@[-`{-~]/g, "\\$&");

/** Lines outside fenced code: [text, isCode]. */
function split(text: string): { line: string; code: boolean }[] {
  const out: { line: string; code: boolean }[] = [];
  let fence: { char: string; size: number } | undefined;
  for (const line of text.split("\n")) {
    const m = FENCE.exec(line);
    if (!fence) {
      if (m && !(m[1]![0] === "`" && m[2]!.includes("`"))) {
        fence = { char: m[1]![0]!, size: m[1]!.length };
        out.push({ line, code: true });
      } else out.push({ line, code: false });
    } else {
      out.push({ line, code: true });
      if (m && m[1]![0] === fence.char && m[1]!.length >= fence.size && m[2]!.trim() === "") fence = undefined;
    }
  }
  return out;
}

/** The text to parse, or `undefined` when it must be shown as plain text. */
export function boundMarkdown(text: string): string | undefined {
  if (text.length > MAX_CHARS) return undefined;
  let delimiters = 0;
  const lines = split(text).map(({ line, code }) => {
    if (code) return line;
    if (line.length > MAX_LINE) return asText(line);
    delimiters += line.match(DELIMITER)?.length ?? 0;
    return limitIndent(limitMarkers(line));
  });
  return delimiters > MAX_DELIMITERS ? undefined : lines.join("\n");
}

const ROW = /^ {0,3}\|/;
/** The cells of a table row: its text split at "|", without the pipes at its ends. */
function cells(line: string): string[] {
  let s = line.trim();
  if (s.startsWith("|")) s = s.slice(1);
  if (s.endsWith("|") && !s.endsWith("\\|")) s = s.slice(0, -1);
  return s.split("|");
}
const DELIMITER_CELL = /^\s*:?-+:?\s*$/;

/**
 * A streaming text without the table it is still receiving the head of (KIN-483): until the delimiter row under the head
 * has arrived (as many cells as the head), the trailing rows are held back, so the text never shows "| a | b |" and then
 * jumps into a table. Fenced code is left as it is (an unclosed fence already draws as a code block). Linear.
 */
export function holdUnfinished(text: string): string {
  const parts = split(text);
  let start = parts.length;
  while (start > 0 && !parts[start - 1]!.code && ROW.test(parts[start - 1]!.line)) start--;
  if (start === parts.length) return text;
  const head = parts[start]!.line;
  const delimiter = parts[start + 1]?.line;
  if (delimiter !== undefined) {
    const want = cells(head).length;
    const got = cells(delimiter);
    if (got.length === want && got.every((c) => DELIMITER_CELL.test(c))) return text;
  }
  return parts.slice(0, start).map((p) => p.line).join("\n");
}

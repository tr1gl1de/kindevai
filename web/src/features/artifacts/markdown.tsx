import type { ReactNode } from "react";
import "./artifacts.css";
import { ExternalLink } from "../../ui/ExternalLink";

/*
 * Markdown for untrusted agent files (KIN-135). Only React elements from a fixed set are produced — headings,
 * paragraphs, lists, quotes, rules, fenced code, `code`, **bold**, *italic* and links — never
 * dangerouslySetInnerHTML: raw HTML stays text. Links are http(s) or mailto only and open in a new tab without an
 * opener or referrer; images are never fetched (their alt text is shown instead).
 */

type Block =
  | { kind: "h"; level: 1 | 2 | 3 | 4 | 5 | 6; text: string }
  | { kind: "p" | "quote"; lines: string[] }
  | { kind: "ul" | "ol"; items: string[] }
  | { kind: "code"; text: string }
  | { kind: "hr" };

// Every pattern is anchored and linear: the text is untrusted, so nothing here may backtrack (no ReDoS).
const heading = /^ {0,3}(#{1,6})[ \t]+/;
const bullet = /^\s*[-*+]\s+(.*)$/;
const numbered = /^\s*\d{1,9}[.)]\s+(.*)$/;
const fence = /^\s*(```|~~~)/;
const quote = /^ {0,3}>\s?(.*)$/;
/** Lines longer than this are plain text: no block or inline syntax is looked for in them. */
const MAX_SYNTAX_LINE = 10_000;
/** Inline syntax (code, links, emphasis) is looked for only in lines up to this length (each scan is O(n²) at worst). */
const MAX_INLINE_LINE = 2_000;

/** A thematic break: at most 3 leading spaces, then 3+ of one of - * _ (spaces between allowed). */
function isRule(l: string): boolean {
  if (l.length > MAX_SYNTAX_LINE || /^ {4}/.test(l)) return false;
  return /^([-*_])\1{2,}$/.test(l.replace(/[ \t]/g, ""));
}

/** The heading's level and text (closing #s removed), or undefined. */
function headingOf(l: string): { level: number; text: string } | undefined {
  if (l.length > MAX_SYNTAX_LINE) return undefined;
  const m = heading.exec(l);
  if (!m) return undefined;
  let text = l.slice(m[0].length).trimEnd();
  let end = text.length;
  while (end > 0 && text[end - 1] === "#") end--;
  if (end === 0 || /\s/.test(text[end - 1] ?? "")) text = text.slice(0, end).trimEnd();
  return { level: (m[1] ?? "#").length, text };
}

function startsBlock(l: string): boolean {
  if (l.length > MAX_SYNTAX_LINE) return false;
  return headingOf(l) !== undefined || fence.test(l) || bullet.test(l) || numbered.test(l) || quote.test(l) || isRule(l);
}

function parse(text: string): Block[] {
  const out: Block[] = [];
  const lines = text.replace(/\r\n?/g, "\n").split("\n");
  let i = 0;
  while (i < lines.length) {
    const line = lines[i] ?? "";
    const f = line.length > MAX_SYNTAX_LINE ? null : fence.exec(line);
    if (f) {
      const body: string[] = [];
      i++;
      while (i < lines.length && !(lines[i] ?? "").trim().startsWith(f[1] ?? "```")) body.push(lines[i++] ?? "");
      i++;
      out.push({ kind: "code", text: body.join("\n") });
      continue;
    }
    if (line.trim() === "") {
      i++;
      continue;
    }
    if (line.length > MAX_SYNTAX_LINE) {
      out.push({ kind: "p", lines: [line] });
      i++;
      continue;
    }
    if (isRule(line)) {
      out.push({ kind: "hr" });
      i++;
      continue;
    }
    const h = headingOf(line);
    if (h) {
      out.push({ kind: "h", level: h.level as 1, text: h.text });
      i++;
      continue;
    }
    if (quote.test(line)) {
      const body: string[] = [];
      while (i < lines.length && quote.test(lines[i] ?? "")) body.push(quote.exec(lines[i++] ?? "")?.[1] ?? "");
      out.push({ kind: "quote", lines: body });
      continue;
    }
    const list = bullet.test(line) ? (["ul", bullet] as const) : numbered.test(line) ? (["ol", numbered] as const) : undefined;
    if (list) {
      const [kind, re] = list;
      const items: string[] = [];
      while (i < lines.length && re.test(lines[i] ?? "")) items.push(re.exec(lines[i++] ?? "")?.[1] ?? "");
      out.push({ kind, items });
      continue;
    }
    const para: string[] = [];
    while (i < lines.length) {
      const l = lines[i] ?? "";
      if (l.trim() === "" || startsBlock(l)) break;
      para.push(l);
      i++;
    }
    out.push({ kind: "p", lines: para });
  }
  return out;
}

const safeHref = (href: string) => /^(https?:\/\/|mailto:)/i.test(href.trim());

// `code` | ![alt](src) | [text](href) | **bold** | *italic* / _italic_
const token = /(`[^`\n]+`|!\[[^\]\n]*\]\([^)\n]*\)|\[[^\]\n]+\]\([^)\s\n]*\)|\*\*[^*\n]+\*\*|\*[^*\n]+\*|(?<!\w)_[^_\n]+_(?!\w))/g;

function inline(text: string): ReactNode[] {
  if (text.length > MAX_INLINE_LINE) return [text];
  return text.split(token).map((part, i) => {
    if (part.length > 2 && part.startsWith("`") && part.endsWith("`")) return <code key={i}>{part.slice(1, -1)}</code>;
    const img = /^!\[([^\]]*)\]\(([^)]*)\)$/.exec(part);
    if (img) return img[1] || part; // no network images: the alt text (or the source) stays as text
    const link = /^\[([^\]]+)\]\(([^)\s]*)\)$/.exec(part);
    if (link) {
      const [, label = "", href = ""] = link;
      return safeHref(href) ? (
        <ExternalLink key={i} href={href.trim()}>
          {label}
        </ExternalLink>
      ) : (
        label
      );
    }
    if (part.length > 4 && part.startsWith("**") && part.endsWith("**")) return <strong key={i}>{part.slice(2, -2)}</strong>;
    if (part.length > 2 && /^(\*[^*]+\*|_[^_]+_)$/.test(part)) return <em key={i}>{part.slice(1, -1)}</em>;
    return part;
  });
}

const lines = (ls: string[]) =>
  ls.map((l, j) => (
    <span key={j}>
      {j > 0 && <br />}
      {inline(l)}
    </span>
  ));

export function MarkdownView({ text }: { text: string }) {
  return (
    <div className="markdown-view">
      {parse(text).map((b, i) => {
        switch (b.kind) {
          case "h": {
            // Under the preview's own h2 title: # becomes h3, deeper levels follow, capped at h6.
            const H = `h${Math.min(b.level + 2, 6)}` as "h3";
            return <H key={i}>{inline(b.text)}</H>;
          }
          case "code":
            return (
              <pre key={i}>
                <code>{b.text}</code>
              </pre>
            );
          case "hr":
            return <hr key={i} />;
          case "quote":
            return (
              <blockquote key={i}>
                <p>{lines(b.lines)}</p>
              </blockquote>
            );
          case "ul":
          case "ol": {
            const L = b.kind;
            return (
              <L key={i}>
                {b.items.map((it, j) => (
                  <li key={j}>{inline(it)}</li>
                ))}
              </L>
            );
          }
          default:
            return <p key={i}>{lines(b.lines)}</p>;
        }
      })}
    </div>
  );
}

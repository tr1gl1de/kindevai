import type { ReactNode } from "react";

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

const heading = /^\s{0,3}(#{1,6})\s+(.*?)\s*#*\s*$/;
const bullet = /^\s*[-*+]\s+(.*)$/;
const numbered = /^\s*\d{1,9}[.)]\s+(.*)$/;
const fence = /^\s*(```|~~~)/;
const quote = /^\s{0,3}>\s?(.*)$/;
const rule = /^\s{0,3}([-*_])(\s*\1){2,}\s*$/;

function startsBlock(l: string): boolean {
  return heading.test(l) || fence.test(l) || bullet.test(l) || numbered.test(l) || quote.test(l) || rule.test(l);
}

function parse(text: string): Block[] {
  const out: Block[] = [];
  const lines = text.replace(/\r\n?/g, "\n").split("\n");
  let i = 0;
  while (i < lines.length) {
    const line = lines[i] ?? "";
    const f = fence.exec(line);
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
    if (rule.test(line)) {
      out.push({ kind: "hr" });
      i++;
      continue;
    }
    const h = heading.exec(line);
    if (h) {
      out.push({ kind: "h", level: (h[1] ?? "#").length as 1, text: h[2] ?? "" });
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
const token = /(`[^`\n]+`|!\[[^\]\n]*\]\([^)\n]*\)|\[[^\]\n]+\]\([^)\s\n]*\)|\*\*[^*\n]+\*\*|\*[^*\n]+\*|_[^_\n]+_)/g;

function inline(text: string): ReactNode[] {
  return text.split(token).map((part, i) => {
    if (part.length > 2 && part.startsWith("`") && part.endsWith("`")) return <code key={i}>{part.slice(1, -1)}</code>;
    const img = /^!\[([^\]]*)\]\(([^)]*)\)$/.exec(part);
    if (img) return img[1] || part; // no network images: the alt text (or the source) stays as text
    const link = /^\[([^\]]+)\]\(([^)\s]*)\)$/.exec(part);
    if (link) {
      const [, label = "", href = ""] = link;
      return safeHref(href) ? (
        <a key={i} href={href.trim()} target="_blank" rel="noopener noreferrer">
          {label}
        </a>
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

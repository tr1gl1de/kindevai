import { Fragment, type ReactNode } from "react";
import ReactMarkdown, { type Components } from "react-markdown";
import remarkGfm from "remark-gfm";
import { CodeBlock } from "./CodeBlock";
import { ExternalLink } from "./ExternalLink";

/*
 * The agent's words with Claude-style formatting (KIN-406): headings, lists, **bold**, *italic*, ~~strike~~, `code`,
 * fenced blocks, tables and links, by react-markdown + remark-gfm. The text is untrusted: raw HTML stays text (no
 * rehype-raw, never dangerouslySetInnerHTML), links are http(s) or mailto only and open in a new tab without an opener
 * or referrer (ui/ExternalLink), images are never fetched (their alt text is shown).
 */

const SCHEMES = new Set(["http", "https", "mailto"]);

/** The URL when it is http, https or mailto; "" for anything else (javascript:, data:, relative, protocol-relative). */
export function safeUrl(url: string): string {
  // Browsers drop control characters and spaces inside a scheme ("java\tscript:"), so the check does too.
  // eslint-disable-next-line no-control-regex
  const scheme = /^([a-z][a-z0-9+.-]*):/i.exec(url.replace(/[\u0000- \u007f]/g, ""));
  return scheme && SCHEMES.has(scheme[1]!.toLowerCase()) ? url.trim() : "";
}

type HeadingTag = "h3" | "h4" | "h5" | "h6";
/** The agent's "#" is never the page's title: its headings start two levels down (h1 → h3) and stop at h6. */
const heading = (level: number) => {
  const Tag = `h${Math.min(6, level + 2)}` as HeadingTag;
  return ({ children }: { children?: ReactNode }) => <Tag>{children}</Tag>;
};

const link: Components["a"] = ({ href, children }) => {
  const safe = safeUrl(href ?? "");
  return safe ? <ExternalLink href={safe}>{children}</ExternalLink> : <span>{children}</span>;
};
const image: Components["img"] = ({ alt }) => (alt ? <span>{alt}</span> : null);

/** What a language's name may be: anything else (long, markup, spaces) is shown as plain code. */
const LANGUAGE = /^[a-z0-9+#._-]{1,24}$/;

/** The language of a fenced block (```json → "json"); "" when there is none or it is no plain name. */
function languageOf(node: unknown): string {
  const code = (node as { children?: { properties?: { className?: unknown } }[] } | undefined)?.children?.[0];
  const classes = code?.properties?.className;
  const lang = Array.isArray(classes) ? classes.map(String).find((c) => c.startsWith("language-")) : undefined;
  const name = lang ? lang.slice("language-".length).toLowerCase() : "";
  return LANGUAGE.test(name) ? name : "";
}

/** The plain text of a fenced block, as it is copied: without the newline that closes the fence. */
function textOf(node: unknown): string {
  const n = node as { type?: string; value?: unknown; children?: unknown[] } | undefined;
  if (!n) return "";
  if (n.type === "text") return String(n.value ?? "");
  return (n.children ?? []).map(textOf).join("");
}

function blockComponents(fold?: Record<string, string>): Components {
  return {
    h1: heading(1),
    h2: heading(2),
    h3: heading(3),
    h4: heading(4),
    h5: heading(5),
    h6: heading(6),
    a: link,
    img: image,
    // A wide table scrolls inside its frame, the page never does (WCAG 1.4.10); browsers let the keyboard into a
    // scrolling frame without content to focus (Chrome 130+, Firefox), like the app's other table frames.
    table: ({ children }) => (
      <div className="md-table">
        <table>{children}</table>
      </div>
    ),
    pre: ({ node, children }) => {
      const language = languageOf(node);
      const label = fold && language && Object.hasOwn(fold, language) ? fold[language] : undefined;
      // KIN-429: the language over the block and a button that copies it; a fold wraps the whole block, head included.
      const pre = <CodeBlock language={language} code={textOf(node).replace(/\n$/, "")}>{children}</CodeBlock>;
      return label ? (
        <details className="md-fold">
          <summary>{label}</summary>
          {pre}
        </details>
      ) : (
        pre
      );
    },
  };
}

/** One line: blocks lose their frame; the stylesheet puts a space between them (styles/markdown.css). */
const spaced = ({ children }: { children?: ReactNode }) => <span className="md-part">{children}</span>;
const bare = ({ children }: { children?: ReactNode }) => <Fragment>{children}</Fragment>;
const INLINE: Components = {
  p: spaced, h1: spaced, h2: spaced, h3: spaced, h4: spaced, h5: spaced, h6: spaced, li: spaced, th: spaced, td: spaced,
  ul: bare, ol: bare, blockquote: bare, table: bare, thead: bare, tbody: bare, tr: bare, pre: bare,
  hr: () => null,
  a: link,
  img: image,
};

const PLUGINS = [remarkGfm];

/** Nesting a reader can follow: deeper list/quote markers and indentation are flattened (KIN-410). */
const MAX_NESTING = 8;
const MAX_INDENT = 64;
const MARKERS = /^(?:[ \t]*(?:[-*+]|\d{1,9}[.)]|>)(?:[ \t]+|$)){9,}/;
const MARKER = /^[ \t]*(?:[-*+]|\d{1,9}[.)]|>)(?:[ \t]+|$)/;

/**
 * The text is untrusted: "- - - - … y" nests a list per marker, which costs quadratic time and overflows the stack of
 * the parser's tree walkers. Lines keep at most MAX_NESTING container markers and MAX_INDENT columns of indentation.
 */
export function limitNesting(text: string): string {
  return text
    .split("\n")
    .map((line) => {
      let rest = line;
      if (MARKERS.test(rest)) {
        let kept = "";
        for (let i = 0; i < MAX_NESTING; i++) {
          const m = MARKER.exec(rest)!;
          kept += m[0];
          rest = rest.slice(m[0].length);
        }
        // What is left is text: its own markers are dropped so they cannot nest further.
        rest = kept + rest.replace(/^(?:[ \t]*(?:[-*+]|\d{1,9}[.)]|>)(?:[ \t]+|$))+/, "");
      }
      const lead = /^[ \t]*/.exec(rest)![0];
      return lead.length > MAX_INDENT ? " ".repeat(MAX_INDENT) + rest.slice(lead.length) : rest;
    })
    .join("\n");
}

/**
 * A one-line text that begins like a list ("1. Add X", "2) Then", "- note") is a title, not a list: its marker is
 * escaped so the number or dash stays (a list in inline mode would lose it).
 */
export const escapeListStart = (text: string) =>
  text.replace(/^( {0,3})(\d{1,9})([.)])(?=[ \t]|$)/gm, "$1$2\\$3").replace(/^( {0,3})([-*+])(?=[ \t]|$)/gm, "$1\\$2");

/**
 * Untrusted Markdown in the brand's type (styles/markdown.css). `inline`: a one-line text (a step's title, an item of a
 * list) keeps its emphasis, code and links but no blocks. `fold`: fenced blocks of these languages are folded under the
 * given label (the plan's JSON in a chat answer: no raw JSON in the owner's view).
 */
export function Markdown({ text, inline, fold }: { text: string; inline?: boolean; fold?: Record<string, string> }) {
  const body = (
    <ReactMarkdown remarkPlugins={PLUGINS} urlTransform={safeUrl} components={inline ? INLINE : blockComponents(fold)}>
      {limitNesting(inline ? escapeListStart(text) : text)}
    </ReactMarkdown>
  );
  return inline ? <span className="md md-inline">{body}</span> : <div className="md">{body}</div>;
}

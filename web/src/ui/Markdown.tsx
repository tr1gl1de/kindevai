import { Fragment, createContext, memo, useContext, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import ReactMarkdown, { type Components } from "react-markdown";
import { Link, useInRouterContext } from "react-router";
import remarkBreaks from "remark-breaks";
import remarkGfm from "remark-gfm";
import { boundMarkdown, holdUnfinished } from "./markdownLimits";
import { remarkRefs } from "./markdownRefs";
import { Chip } from "./Chip";
import { CodeBlock } from "./CodeBlock";
import { ExternalLink } from "./ExternalLink";
import { fileIcon } from "./icons";
import { Disclosure } from "./Disclosure";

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

/** An issue key of the agent's words, linked to its card (KIN-483): in the app by the router, elsewhere a plain link. */
function IssueLink({ issue }: { issue: string }) {
  const routed = useInRouterContext();
  const to = `/issues/${encodeURIComponent(issue)}`;
  return routed ? <Link className="md-issue" to={to}>{issue}</Link> : <a className="md-issue" href={to}>{issue}</a>;
}

/** The spans markdownRefs marks: a file path as a path chip, an issue key as a link. Nothing else makes a span. */
const reference: Components["span"] = ({ className, children }) => {
  if (className === "md-path") return <Chip code icon={fileIcon}>{children}</Chip>;
  if (className === "md-issue" && typeof children === "string") return <IssueLink issue={children} />;
  return <span>{children}</span>;
};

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

/** The labels of folded languages (Markdown's `fold`), read by the code blocks: the components stay one set. */
const FoldLabels = createContext<Record<string, string> | undefined>(undefined);

/** A fenced block; one component for every render, so a block that streams in keeps its state (colours, fold). */
function Pre({ node }: { node?: unknown }) {
  const fold = useContext(FoldLabels);
  const language = languageOf(node);
  const label = fold && language && Object.hasOwn(fold, language) ? fold[language] : undefined;
  // KIN-429: the language over the block and a button that copies it; a fold wraps the whole block, head included.
  const block = <CodeBlock language={language} code={textOf(node).replace(/\n$/, "")} />;
  return label ? (
    <Disclosure className="md-fold" title={label}>
      {block}
    </Disclosure>
  ) : (
    block
  );
}

/**
 * A wide table scrolls inside its frame, the page never does (WCAG 1.4.10). A frame that really scrolls is a labelled
 * region the keyboard can enter (WCAG 2.1.1, axe scrollable-region-focusable, KIN-496); one that fits adds no tab stop.
 */
function TableFrame({ children }: { children?: ReactNode }) {
  const { t } = useTranslation();
  const ref = useRef<HTMLDivElement>(null);
  const [scrolls, setScrolls] = useState(false);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    const measure = () => setScrolls(el.scrollWidth > el.clientWidth + 1);
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(measure);
    observer.observe(el);
    const table = el.firstElementChild;
    if (table) observer.observe(table);
    return () => observer.disconnect();
  }, []);
  const props = scrolls ? { role: "region", tabIndex: 0, "aria-label": t("chat.tableScrolls") } : {};
  return (
    // oxlint-disable-next-line jsx-a11y/no-noninteractive-tabindex -- only a frame that scrolls takes the keyboard
    <div ref={ref} className="md-table" {...props}>
      <table>{children}</table>
    </div>
  );
}

const BLOCK: Components = {
  h1: heading(1),
  h2: heading(2),
  h3: heading(3),
  h4: heading(4),
  h5: heading(5),
  h6: heading(6),
  a: link,
  img: image,
  span: reference,
  table: ({ children }) => <TableFrame>{children}</TableFrame>,
  pre: Pre,
};

/** One line: blocks lose their frame; the stylesheet puts a space between them (styles/markdown.css). */
const spaced = ({ children }: { children?: ReactNode }) => <span className="md-part">{children}</span>;
const bare = ({ children }: { children?: ReactNode }) => <Fragment>{children}</Fragment>;
const INLINE: Components = {
  p: spaced, h1: spaced, h2: spaced, h3: spaced, h4: spaced, h5: spaced, h6: spaced, li: spaced, th: spaced, td: spaced,
  ul: bare, ol: bare, blockquote: bare, table: bare, thead: bare, tbody: bare, tr: bare, pre: bare,
  hr: () => null,
  a: link,
  img: image,
  // A one-line text often sits inside a link or a button (a row, a title): an issue key stays text there, no link in a link.
  span: ({ className, children }) => (className === "md-path" ? <Chip code icon={fileIcon}>{children}</Chip> : <span>{children}</span>),
};

const PLUGINS = [remarkGfm, remarkRefs];
const PLUGINS_BREAKS = [remarkGfm, remarkBreaks, remarkRefs];

/**
 * A one-line text that begins like a list ("1. Add X", "2) Then", "- note") is a title, not a list: its marker is
 * escaped so the number or dash stays (a list in inline mode would lose it).
 */
export const escapeListStart = (text: string) =>
  text.replace(/^( {0,3})(\d{1,9})([.)])(?=[ \t]|$)/gm, "$1$2\\$3").replace(/^( {0,3})([-*+])(?=[ \t]|$)/gm, "$1\\$2");

/**
 * Untrusted Markdown in the brand's type (styles/markdown.css). `inline`: a one-line text (a step's title, an item of a
 * list) keeps its emphasis, code and links but no blocks. `fold`: fenced blocks of these languages are folded under the
 * given label (the plan's JSON in a chat answer: no raw JSON in the owner's view). `breaks`: a single newline is a line
 * break (cards, comments, requests: texts people type), as the retired parser did. `streaming`: the text is still
 * arriving (a chat answer): a table whose head has not finished is held back until it can be drawn as a table (KIN-483).
 * Drawn again only when the text changes: a long chat renders with every message that comes (KIN-435).
 */
export const Markdown = memo(function Markdown({ text, inline, fold, breaks, streaming }: {
  text: string;
  inline?: boolean;
  fold?: Record<string, string>;
  breaks?: boolean;
  streaming?: boolean;
}) {
  // Over the budgets the text is shown as it is (KIN-410); inline texts (a title) keep their line on one line.
  const bounded = boundMarkdown(inline ? escapeListStart(text) : streaming ? holdUnfinished(text) : text);
  if (bounded === undefined) {
    return inline ? <span className="md md-inline">{text}</span> : <pre className="md md-plain">{text}</pre>;
  }
  const body = (
    <ReactMarkdown remarkPlugins={breaks ? PLUGINS_BREAKS : PLUGINS} urlTransform={safeUrl} components={inline ? INLINE : BLOCK}>
      {bounded}
    </ReactMarkdown>
  );
  return inline ? (
    <span className="md md-inline">{body}</span>
  ) : (
    <div className="md">
      <FoldLabels.Provider value={fold}>{body}</FoldLabels.Provider>
    </div>
  );
});

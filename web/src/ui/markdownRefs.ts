/*
 * References in the agent's words (KIN-483), as an IDE agent panel shows them: a file path in inline code becomes a path
 * chip, an issue key in the text ("KIN-12") a link to its card. A remark plugin marks them in the Markdown tree with a
 * class (`md-path`, `md-issue`) that ui/Markdown draws; code, links and raw HTML are never touched, and every scan is a
 * linear regular expression over text the budgets of markdownLimits.ts already bound.
 */

type MdNode = { type: string; value?: string; children?: MdNode[]; data?: Record<string, unknown> };

/** So many issue keys of one text become links; the rest stay text (a pasted log of keys builds no thousands of links). */
export const MAX_ISSUE_LINKS = 200;

/** An issue key: a project prefix and a number. Standards that look like one are not issues. */
const ISSUE = /\b([A-Z][A-Z0-9]{1,9})-([1-9]\d{0,6})\b/g;
const NOT_ISSUES = new Set([
  "AES", "ARM", "CVE", "CWE", "DIN", "ECMA", "GPT", "HTTP", "IEC", "IEEE", "IPV", "ISO", "MD", "PEP", "RFC", "RSA", "SHA",
  "SSL", "TLS", "UTF", "WCAG", "ES", "EN", "GB", "MB", "KB", "TB", "COVID",
]);

const FILE_EXT = new Set([
  "c", "cfg", "cjs", "conf", "cpp", "cs", "css", "csv", "go", "gradle", "h", "html", "ini", "java", "js", "json", "jsx",
  "kt", "lock", "md", "mjs", "mod", "php", "png", "proto", "py", "rb", "rs", "scss", "sh", "sql", "sum", "svg", "swift",
  "toml", "ts", "tsx", "txt", "xml", "yaml", "yml",
]);
/** Segments of a path (no spaces), an optional ":line[:column]". The "/" is not in a segment, so no backtracking. */
const PATH = /^(?:~?\/)?(?:[\w.@+-]+\/)*[\w.@+-]*(?::\d{1,6}(?::\d{1,6})?)?$/;

/** Whether inline code names a file or folder: "web/src/ui/Markdown.tsx:42", "go.mod", "docs/". */
export function isPath(code: string): boolean {
  if (code.length > 200 || !PATH.test(code) || code.includes("://") || !/[a-z]/i.test(code)) return false;
  const bare = code.replace(/(?::\d+)+$/, "");
  if (bare.endsWith("/")) return bare.length > 1 && bare.includes("/");
  const last = bare.slice(bare.lastIndexOf("/") + 1);
  const dot = last.lastIndexOf(".");
  const ext = dot > 0 ? last.slice(dot + 1).toLowerCase() : "";
  return ext !== "" && FILE_EXT.has(ext) && (bare.includes("/") || dot > 0);
}

/** The text split into plain text and issue keys (each a text node drawn as a span with class md-issue). */
function splitIssues(node: MdNode, budget: { left: number }): MdNode[] {
  const text = node.value ?? "";
  const out: MdNode[] = [];
  let at = 0;
  for (const m of text.matchAll(ISSUE)) {
    if (budget.left <= 0) break;
    const before = m.index > 0 ? text[m.index - 1]! : "";
    if (NOT_ISSUES.has(m[1]!) || /[-/.\w]/.test(before)) continue;
    if (m.index > at) out.push({ type: "text", value: text.slice(at, m.index) });
    out.push({ type: "text", value: m[0], data: { hName: "span", hProperties: { className: ["md-issue"] } } });
    budget.left--;
    at = m.index + m[0].length;
  }
  if (at === 0) return [node];
  if (at < text.length) out.push({ type: "text", value: text.slice(at) });
  return out;
}

function walk(node: MdNode, inLink: boolean, budget: { left: number }) {
  if (!node.children) return;
  const out: MdNode[] = [];
  for (const child of node.children) {
    if (child.type === "text" && !inLink) out.push(...splitIssues(child, budget));
    else if (child.type === "inlineCode" && isPath(child.value ?? "")) {
      child.data = { ...child.data, hName: "span", hProperties: { className: ["md-path"] } };
      out.push(child);
    } else {
      walk(child, inLink || child.type === "link" || child.type === "linkReference", budget);
      out.push(child);
    }
  }
  node.children = out;
}

/** The remark plugin: marks paths and issue keys in the tree. */
export function remarkRefs() {
  return (tree: unknown) => walk(tree as MdNode, false, { left: MAX_ISSUE_LINKS });
}

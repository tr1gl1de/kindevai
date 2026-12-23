/**
 * KIN-399: the agents' and people's words without code, for places that show no code (the hybrid shell; owner,
 * 15.12.2026). Fenced blocks (``` or ~~~, any length, indented up to 3 spaces, closed or not), indented code blocks after a
 * blank line and inline `spans` each become one mark that says something was left out. Plain text stays as it is.
 */
export function plainText(text: string, hidden: string): string {
  const mark = `[${hidden}]`;
  const out: string[] = [];
  let fence: { ch: string; len: number } | null = null;
  let blank = true;
  let inIndented = false;
  for (const line of text.split("\n")) {
    if (fence) {
      const close = /^ {0,3}(`{3,}|~{3,})\s*$/.exec(line);
      if (close && close[1]![0] === fence.ch && close[1]!.length >= fence.len) fence = null;
      continue;
    }
    const open = /^ {0,3}(`{3,}|~{3,})/.exec(line);
    if (open) {
      fence = { ch: open[1]![0]!, len: open[1]!.length };
      out.push(mark);
      blank = false;
      continue;
    }
    if ((blank || inIndented) && /^( {4}|\t)/.test(line) && line.trim() !== "") {
      if (!inIndented) out.push(mark);
      inIndented = true;
      continue;
    }
    inIndented = false;
    blank = line.trim() === "";
    out.push(line.replace(/(`+)(?!`)(.+?)(?<!`)\1(?!`)/g, mark));
  }
  return out.join("\n").replace(/\n{3,}/g, "\n\n").trim();
}

const SHORT = 180;
/** A text in one short line: untrusted, plain. */
export function short(text: string, max = SHORT): string {
  const line = text.replace(/\s+/g, " ").trim();
  return line.length > max ? `${line.slice(0, max).trimEnd()}…` : line;
}

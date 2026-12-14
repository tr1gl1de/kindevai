/** A parsed CSV: at most maxRows rows (the header included); total counts every row of the text. */
export interface Csv {
  rows: string[][];
  total: number;
  truncated: boolean;
}

/** The delimiter the first line uses most: comma, semicolon or tab. */
function delimiter(text: string): string {
  const first = text.slice(0, text.search(/\r?\n|$/));
  const count = (d: string) => first.split(d).length;
  return [",", ";", "\t"].reduce((best, d) => (count(d) > count(best) ? d : best), ",");
}

/**
 * RFC 4180 CSV (quoted fields with "" escapes and line breaks, CRLF or LF) for the preview. Rows past maxRows are
 * counted, not kept, so a big file costs no more memory than the rows shown.
 */
export function parseCsv(text: string, maxRows: number): Csv {
  const d = delimiter(text);
  const rows: string[][] = [];
  let total = 0;
  let row: string[] = [];
  let field = "";
  let quoted = false;
  let started = false; // the current row has content (a final newline does not make an empty row)
  const endRow = () => {
    row.push(field);
    if (total < maxRows) rows.push(row);
    total++;
    row = [];
    field = "";
    started = false;
  };
  for (let i = 0; i < text.length; i++) {
    const c = text[i];
    if (quoted) {
      if (c === '"') {
        if (text[i + 1] === '"') {
          field += '"';
          i++;
        } else quoted = false;
      } else field += c;
      continue;
    }
    if (c === '"') {
      quoted = true;
      started = true;
    } else if (c === d) {
      row.push(field);
      field = "";
      started = true;
    } else if (c === "\n" || c === "\r") {
      if (c === "\r" && text[i + 1] === "\n") i++;
      endRow();
    } else {
      field += c;
      started = true;
    }
  }
  if (started || field || row.length) endRow();
  return { rows, total, truncated: total > rows.length };
}

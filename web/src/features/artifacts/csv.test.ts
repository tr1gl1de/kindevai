import { describe, expect, it } from "vitest";
import { parseCsv } from "./csv";

describe("parseCsv", () => {
  it("parses quoted fields with commas, quotes and line breaks", () => {
    const r = parseCsv('name,note\n"Doe, J","say ""hi""\nthere"\nx,y\n', 100);
    expect(r.rows).toEqual([["name", "note"], ["Doe, J", 'say "hi"\nthere'], ["x", "y"]]);
    expect(r.truncated).toBe(false);
  });

  it("detects a semicolon or tab delimiter from the first line", () => {
    expect(parseCsv("a;b\n1;2", 10).rows).toEqual([["a", "b"], ["1", "2"]]);
    expect(parseCsv("a\tb\n1\t2", 10).rows).toEqual([["a", "b"], ["1", "2"]]);
  });

  it("stops at the row cap and counts the rows it saw", () => {
    const text = Array.from({ length: 1500 }, (_, i) => `r${i},${i}`).join("\n");
    const r = parseCsv(text, 1000);
    expect(r.rows).toHaveLength(1000);
    expect(r.truncated).toBe(true);
    expect(r.total).toBe(1500);
  });

  it("handles CRLF and a missing final newline", () => {
    expect(parseCsv("a,b\r\n1,2", 10).rows).toEqual([["a", "b"], ["1", "2"]]);
  });
});

import { describe, expect, it } from "vitest";
import { plainText } from "./plainText";

describe("plainText (KIN-399)", () => {
  const h = "code";
  it.each([
    ["fenced", "Use a table.\n```sql\nCREATE TABLE x;\n```\nDone.", "Use a table.\n[code]\nDone."],
    ["tildes", "A\n~~~\nfoo()\n~~~\nB", "A\n[code]\nB"],
    ["long fence with an inner one", "A\n````md\n```\nx\n```\n````\nB", "A\n[code]\nB"],
    ["indented fence", "A\n   ```\nx\n   ```\nB", "A\n[code]\nB"],
    ["unclosed", "A\n```\nrm -rf /", "A\n[code]"],
    ["indented block", "A\n\n    x := 1\n    y := 2\n\nB", "A\n\n[code]\n\nB"],
    ["inline", "Run `make test` and ``a`b`` now.", "Run [code] and [code] now."],
    ["plain", "Nothing technical here.\n  Indented a little.", "Nothing technical here.\n  Indented a little."],
  ])("%s", (_, input, want) => {
    expect(plainText(input, h)).toBe(want);
  });
});

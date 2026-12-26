// @vitest-environment node
// KIN-677: the look of a conversation as a contract over its four sheets (docs/design/calm-ui.md); jsdom has no layout.
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { parse, type Rule } from "postcss";
import { describe, expect, it } from "vitest";

const styles = fileURLToPath(new URL("../styles/", import.meta.url));
const all: { file: string; selectors: string[]; top: boolean; media: string; decls: Record<string, string> }[] = [];
for (const file of ["chat.css", "markdown.css", "attachments.css", "decision-card.css"]) {
  parse(readFileSync(styles + file, "utf8")).walkRules((rule: Rule) => {
    const decls: Record<string, string> = {};
    rule.walkDecls((d) => void (decls[d.prop] = d.value));
    all.push({ file, selectors: rule.selectors.map((s) => s.replace(/\s+/g, " ")), top: rule.parent?.type === "root", media: rule.parent?.type === "atrule" && "params" in rule.parent ? String(rule.parent.params) : "", decls });
  });
}
/** Everything the rules with exactly this selector say, outside media queries. */
const said = (selector: string) => Object.assign({}, ...all.filter((r) => r.top && r.selectors.includes(selector)).map((r) => r.decls)) as Record<string, string>;
const drawn = (value: string | undefined) => value !== undefined && !/^(0|none|1px solid transparent)$/.test(value);

describe("messages (criterion 1)", () => {
  it("draws nothing around the agent's answer", () => {
    const own = said(".message-agent > .message-answer");
    expect(Object.keys(own).filter((p) => /^(border|background|box-shadow|padding)/.test(p))).toEqual([]);
  });

  it("sets the agent's words in the display face, in a column of --width-text", () => {
    for (const s of [".message-agent > .message-answer .md :is(p, ul, ol, blockquote)", ".message-agent > .message-answer > :is(.chat-plain-text, .discussion-text)"]) {
      expect([s, said(s)["font-family"]]).toEqual([s, "var(--font-display)"]);
    }
    expect(said(".message-agent > .message-answer > :is(.chat-plain-text, .discussion-text)")["max-width"]).toBe("var(--width-text)");
    expect(said(".md :is(p, ul, ol, blockquote)")["max-width"]).toBe("var(--width-text)");
    expect(said(".message-list-content")["font-size"]).toBe("var(--size-read)");
  });

  it("puts the person's words on a tonal plate: no line, no shadow, one corner", () => {
    const plate = said(".message-bubble");
    expect([plate.background, plate["border-radius"], plate["box-shadow"], drawn(plate.border)]).toEqual(["var(--action-fill)", "var(--radius-lg)", undefined, false]);
  });
});

describe("activity (criterion 2)", () => {
  it("is muted, in the size of the interface, without a rail; only a failure has a colour", () => {
    expect([said(".activity-fold").color, said(".activity-fold")["font-size"]]).toEqual(["var(--muted)", "var(--size-ui)"]);
    expect(said(".activity-fold-body")["border-inline-start"]).toBeUndefined();
    const toned = all.filter((r) => r.selectors.some((s) => s.includes(".activity-fold-status")) && r.decls.color);
    expect(said(".activity-fold-failed").color).toBe("var(--danger)");
    expect(toned.map((r) => [r.selectors, r.decls.color])).toEqual([[['.activity-fold[data-status="failed"] .activity-fold-status'], "var(--danger)"]]);
  });
});

describe("review of KIN-677", () => {
  it("never cuts how many calls failed: the title gives way", () => {
    expect([said(".activity-fold-failed").flex, said(".activity-fold-failed")["white-space"], said(".activity-fold-title").flex]).toEqual(["none", "nowrap", "0 1 auto"]);
  });

  it("lets a hint wrap where there is no pointer to show its title", () => {
    const touch = all.filter((r) => r.media === "(max-width: 767.98px), (pointer: coarse)" && r.selectors.includes(".composer-hint"));
    expect(touch.map((r) => r.decls["white-space"])).toEqual(["normal"]);
  });

  it("shows the time of a message that goes on at the pointer and the focus, taking no room", () => {
    expect([said(".message-when").position, said(".message-when").opacity]).toEqual(["absolute", "0"]);
    const shown = all.find((r) => r.selectors.includes(".message:is(:hover, :focus-within) > .message-when"))!;
    expect([shown.media, shown.decls.opacity]).toEqual(["(hover: hover) and (pointer: fine)", "1"]);
  });

  it("centres the reading column on a page of its own, not in the side panel", () => {
    expect(said(".chat-column")["margin-inline"]).toBeUndefined();
    for (const s of [".task-feed-tab", ".task-feed-screen", ".project-chat-screen"]) expect([s, said(`.chat-column${s}`)["margin-inline"]]).toEqual([s, "auto"]);
    expect(said(".chat-column.task-feed-panel")).toEqual({});
  });
});

describe("composer (criterion 3)", () => {
  it("is one surface with the edge of a field, and nothing with a frame of its own inside", () => {
    expect([said(".composer").border, said(".composer")["border-radius"]]).toEqual(["1px solid var(--field-edge)", "var(--radius-xl)"]);
    expect([said(".composer-text").border, said(".composer-text").background, said(".composer-text")["box-shadow"]]).toEqual(["0", "transparent", "none"]);
  });

  it("keeps a hint on one line", () => {
    const hint = said(".composer-hint");
    expect([hint["white-space"], hint["text-overflow"], hint.overflow]).toEqual(["nowrap", "ellipsis", "hidden"]);
  });
});

describe("decision card (criterion 4)", () => {
  it("has no tinted head, no line under it and no Honey", () => {
    const rules = all.filter((r) => r.file === "decision-card.css");
    expect(rules.filter((r) => Object.values(r.decls).some((v) => /--warn-bg|--primary\b/.test(v))).flatMap((r) => r.selectors)).toEqual([]);
    const head = said(".decision-card-head");
    expect([head.background, head["border-bottom"]]).toEqual([undefined, undefined]);
  });

  it("frames no option, and gives the chosen one a fill", () => {
    const framed = all.filter((r) => r.selectors.some((s) => /\.decision-option(-live|-read)?(\[data-chosen\])?$/.test(s)) && Object.entries(r.decls).some(([p, v]) => p.startsWith("border") && p !== "border-radius" && drawn(v)));
    expect(framed.flatMap((r) => r.selectors)).toEqual([]);
    expect(said(".decision-option-read[data-chosen]").background).toBe("var(--action-fill)");
  });
});

describe("lines and corners (docs/design/calm-ui.md)", () => {
  it("makes no pill of a message's actions", () => {
    const round = all.filter((r) => r.decls["border-radius"] === "var(--radius-full)").flatMap((r) => r.selectors);
    expect(round).toEqual([".decision-option-ring"]);
  });

  it("draws no line in a block of code", () => {
    for (const s of [".code-block", ".code-block-head", ".code-block-foot", ".md pre", ".folded-output pre", ".md :not(pre, .chip) > code"]) {
      const lines = Object.entries(said(s)).filter(([p, v]) => /^border(-(top|bottom))?$/.test(p) && drawn(v));
      expect([s, lines]).toEqual([s, []]);
    }
  });
});

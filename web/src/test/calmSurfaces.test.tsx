// KIN-674: a page is read by its air and headings, not by boxes. jsdom has no layout, so the sheets are the contract.
import { screen } from "@testing-library/react";
import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { http } from "msw";
import { MemoryRouter } from "react-router";
import { Button } from "../ui/Button";
import { DescriptionList } from "../ui/DescriptionList";
import { EmptyState, PageHeading } from "../ui/feedback";
import { Intro } from "../ui/Intro";
import { PageHeader } from "../ui/PageHeader";
import { StatTile, StatTiles } from "../ui/StatTile";
import { baseCss } from "./baseCss";
import { json, owner, server } from "./msw";
import { renderApp, renderWithI18n } from "./render";

const features = join(dirname(fileURLToPath(import.meta.url)), "../features");
const css = baseCss().replace(/\/\*[\s\S]*?\*\//g, "");
// Rules under forced colours say what stands in for a lost fill; the rest of the contracts are about the usual colours.
const usual = css.replace(/@media \(forced-colors: active\) \{(?:[^{}]*\{[^{}]*\})*\s*\}/g, "");
const rules = [...usual.matchAll(/([^{}]+)\{([^{}]*)\}/g)].map((m) => ({
  selectors: m[1]!.trim().replace(/\s+/g, " ").split(/,\s*(?![^()]*\))/),
  decls: Object.fromEntries(m[2]!.split(";").filter((d) => d.includes(":")).map((d) => [d.slice(0, d.indexOf(":")).trim(), d.slice(d.indexOf(":") + 1).trim()])),
}));
const decl = (selector: string, prop: string) =>
  rules.filter((r) => r.selectors.includes(selector)).map((r) => r.decls[prop]).filter((v) => v !== undefined).at(-1);
/** Every line or frame a selector draws, wherever in the base sheet. */
const lines = (match: RegExp) =>
  rules.flatMap((r) =>
    r.selectors.filter((s) => match.test(s)).flatMap((s) =>
      Object.entries(r.decls)
        .filter(([p, v]) => /^border(-(top|bottom|block|block-start|block-end))?(-width)?$/.test(p) && !/^(0|none)( 0)*$/.test(v))
        .map(([p, v]) => `${s} { ${p}: ${v} }`),
    ),
  );

describe("KIN-674 criterion 1: cards lie flat, sections are parted by space, no frame in a frame", () => {
  it("gives a card no shadow", () => {
    expect(rules.filter((r) => r.selectors.some((s) => /\.card\b/.test(s)) && r.decls["box-shadow"] && r.decls["box-shadow"] !== "none")).toEqual([]);
  });

  it("parts sections by --gap-section", () => {
    expect([decl(".page-section", "margin-top"), decl(".section", "margin-top")]).toEqual(["var(--gap-section)", "var(--gap-section)"]);
  });

  // A block has no margin of its own, so whatever holds blocks parts them, whichever sheet laid it out.
  it("gives any container of section blocks the gap between sections", () => {
    const holder = ":is(div, section):has(> .section-block)";
    expect(decl(holder, "row-gap")).toBe("var(--gap-section)");
    const box = document.createElement("div");
    box.className = "issue-rest";
    box.innerHTML = '<section class="page-section section-block"></section>';
    expect(box.matches(holder)).toBe(true);
  });

  it("draws no line or frame around a section, its heading, a folded block or a flat card", () => {
    expect(lines(/\.(page-section|section-block|section-stack|section-head|card-footer|disclosure-group)\b/)).toEqual([]);
    expect(lines(/\.card\.flat/)).toEqual([]);
    for (const s of [".section-block", ".section-stack"]) expect([s, decl(s, "background")]).toEqual([s, undefined]);
  });

  it("makes a card inside a card a section of it, unless it warns", () => {
    const nested = ".card :where(.card:not(.warn, .secret))";
    expect([decl(nested, "border"), decl(nested, "background"), decl(nested, "padding")]).toEqual(["0", "transparent", "0"]);
  });

  it("keeps the room inside a nested card that still has a frame of its own", () => {
    const current = readFileSync(`${features}/planDiscussion/planDiscussion.css`, "utf8").replace(/\/\*[\s\S]*?\*\//g, "");
    expect(/\.discussion-revision-current \{([^}]*)\}/.exec(current)![1]).toContain("padding: var(--card-pad)");
  });

  it("draws no divider between the rows of a list of cards", () => {
    expect(lines(/\.card-rows\b/)).toEqual([]);
  });
});

describe("KIN-674 criterion 2: the page head", () => {
  it("has a heading in the display face with no section icon", async () => {
    expect(decl("h1", "font-family")).toBe("var(--font-display)");
    server.use(http.get("/api/auth/me", () => json(owner)));
    await renderApp("/projects");
    const title = await screen.findByRole("heading", { level: 1 });
    expect(title.querySelector("svg")).toBeNull();
  });

  it("keeps the title plain on its own too", async () => {
    await renderWithI18n(<PageHeading>Alerts</PageHeading>);
    expect(screen.getByRole("heading", { level: 1, name: "Alerts" }).querySelector("svg")).toBeNull();
  });

  it("has one row of actions with one main one", async () => {
    const { container } = await renderWithI18n(
      <MemoryRouter>
        <PageHeader title="build-01" secondary={<Button>Refresh</Button>} action={<Button variant="primary">Approve</Button>} />
      </MemoryRouter>,
    );
    const rows = container.querySelectorAll(".page-head-actions");
    expect(rows).toHaveLength(1);
    expect(rows[0]!.querySelectorAll("button")).toHaveLength(2);
    expect(rows[0]!.querySelectorAll(".primary")).toHaveLength(1);
  });
});

describe("KIN-674 criterion 3: secondary text is muted, nothing is framed for looks", () => {
  it("draws the empty state without a frame and says why in muted words", async () => {
    await renderWithI18n(<EmptyState title="No tasks yet"><p>Create one to start.</p></EmptyState>);
    expect(screen.getByRole("region", { name: "No tasks yet" })).toHaveClass("empty-state");
    expect(lines(/\.empty-state\b/)).toEqual([]);
    expect([decl(".empty-state", "border-radius"), decl(".empty-state p", "color")]).toEqual([undefined, "var(--muted)"]);
  });

  it("mutes the labels of a description list, not its values", async () => {
    await renderWithI18n(<DescriptionList items={[{ label: "Owner", value: "Ann" }]} />);
    expect(screen.getByText("Owner").closest("dl")).toHaveClass("details");
    expect([decl(".details dt", "color"), decl(".details dt", "font-weight"), decl(".details dd", "color")]).toEqual(["var(--muted)", "var(--weight-text)", undefined]);
  });

  it("mutes a stat tile's label and a section's intro", async () => {
    await renderWithI18n(
      <>
        <StatTiles><StatTile label="Tasks done" value={3} /></StatTiles>
        <Intro text="What runs where." />
      </>,
    );
    expect(screen.getByText("Tasks done")).toHaveClass("muted");
    expect(screen.getByText("What runs where.")).toHaveClass("muted");
  });

  it("frames no wizard step, command or secret for looks", () => {
    for (const s of [".command", ".secret-value"]) expect([s, decl(s, "border")]).toEqual([s, undefined]);
    expect(decl(".wizard-steps li", "border")).toBe("var(--control-border) solid transparent");
    expect(decl('.wizard-steps li[aria-current="step"]', "border")).toBeUndefined();
  });

  it("still marks the current wizard step where forced colours drop the fill", () => {
    const forced = /@media \(forced-colors: active\) \{\s*\.wizard-steps li\[aria-current="step"\] \{([^}]*)\}/.exec(css);
    expect(forced?.[1]).toContain("border: 2px solid Highlight");
  });

  it("makes the count beside a navigation item no pill", () => {
    expect(decl(".nav-count", "border-radius")).toBe("var(--radius-sm)");
  });
});

// KIN-678 (docs/design/calm-ui.md): the frame steps back: the side panels lie on the page, one count of what waits, one
// line and one meta line per row. jsdom has no layout, so for looks the stylesheets are the contract.
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { parse, type Rule } from "postcss";
import { afterEach, describe, expect, it } from "vitest";
import type { AgentQueues, Approval } from "../../api/types";
import { json, owner, server } from "../../test/msw";
import { expectAccessible, renderApp } from "../../test/render";
import { stubViewport } from "../../test/viewport";

const SHEETS = ["../../styles/shell.css", "../../styles/nav.css", "../../styles/user-menu.css", "../../styles/layout.css", "../../styles/context-panel.css",
  "../../styles/context-panel-wide.css", "../../styles/project-tree.css", "../../styles/tab-bar.css", "../../styles/blocks.css", "./workbench.css"];
const rules: { selectors: string[]; media: string; decls: Record<string, string> }[] = [];
for (const f of SHEETS) {
  parse(readFileSync(fileURLToPath(new URL(f, import.meta.url)), "utf8")).walkRules((rule: Rule) => {
    const decls: Record<string, string> = {};
    rule.walkDecls((d) => void (decls[d.prop] = d.value));
    const media = rule.parent?.type === "atrule" && "params" in rule.parent ? String(rule.parent.params) : "";
    rules.push({ selectors: rule.selectors.map((s) => s.replace(/\s+/g, " ")), media, decls });
  });
}
const decl = (selector: string, prop: string, media = "") =>
  rules.filter((r) => r.media === media && r.selectors.includes(selector) && r.decls[prop] !== undefined).at(-1)?.decls[prop];
/** Everything a sheet says about the look of these classes: ground, edges, shadow. */
const looks = (classes: string[]) =>
  rules.filter((r) => r.selectors.some((s) => classes.includes(s)))
    .flatMap((r) => Object.entries(r.decls).filter(([p]) => /^(background|border(?!-radius)|box-shadow)/.test(p)).map(([p, v]) => `${r.selectors.join()} ${p}: ${v}`));

const DESKTOP = "(min-width: 1024px)";
const FORCED = "(forced-colors: active)";

const plan: Approval = {
  id: "a1", projectId: "p1", projectName: "Alpha", taskId: "t1", taskTitle: "Add billing tables", planRevision: 2, planHash: "2".repeat(64),
  scope: "execute", reason: "plan", paths: [], risk: "L2", findings: [], state: "pending", requestedAt: "2026-12-15T10:00:00Z", decidedAt: null,
};
const queues = {
  generatedAt: "2026-12-15T10:00:00Z", paused: false, runners: [], agents: [], truncated: false, queue: [],
  running: [{ id: "q1", taskId: "t2", taskTitle: "Apple Pay", stepTitle: "Button", kind: "step", projectId: "p1", status: "running", position: 0,
    eligibleRunners: [], since: "2026-12-15T10:00:00Z", elapsedMs: 0, eta: null }],
} as unknown as AgentQueues;

function serve() {
  sessionStorage.setItem("kindevai.shell", "ide");
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/projects", () => json([{ id: "p1", slug: "alpha", name: "Alpha", myRole: "owner", createdAt: "2026-12-15T10:00:00Z" }])),
    http.get("/api/approvals", () => json([plan])),
    http.get("/api/agent-queues", () => json(queues)),
  );
}

let restore = () => {};
afterEach(() => {
  restore();
  localStorage.clear();
});

describe("side panels lie on the page (criterion 1)", () => {
  it("gives a ground of its own to the centre only", async () => {
    restore = stubViewport(1440);
    serve();
    await renderApp("/");
    const tabs = await screen.findByRole("navigation", { name: "Open tasks" });
    expect([...document.querySelectorAll(".wb-float")]).toEqual([tabs.closest(".wb-centre")]);
    expect(screen.getByRole("complementary", { name: "Projects and tasks" })).toBeInTheDocument();
  });

  it("draws no surface, edge or shadow on the rail and the side panels", () => {
    expect(looks([".wb-rail", ".wb-left", ".wb-right", ".wb-panel-body", ".wb-talk-head", ".wb-top", ".wb-tabs"])).toEqual([]);
    expect(decl(".workbench", "background")).toBe("var(--bg)");
  });

  it("parts the classic frame's columns by space, with no lines between them", () => {
    expect(looks([".sidebar", ".project-tree-wrap", ".runner-list li + li"])).toEqual([]);
    expect([decl(".topbar", "border-bottom"), decl(".topbar", "background", DESKTOP)]).toEqual([undefined, "var(--bg)"]);
    expect([decl(".shell", "background-image", DESKTOP), decl('.shell[data-panel="column"]', "background-image")]).toEqual([undefined, undefined]);
    // On the page a card is the surface; the fade at a column's end is the page's too.
    const column = '.shell[data-panel="column"] .context-panel';
    expect([decl(column, "background"), decl(column, "--card-ground")]).toEqual(["none", "var(--surface)"]);
    expect([decl(".sidebar::after", "background"), decl(`${column}::after`, "background")]).toEqual(Array(2).fill("linear-gradient(to bottom, transparent, var(--bg))"));
  });
});

describe("what waits is counted once (criterion 2)", () => {
  it("counts it in the menu, lists it on the left, and has no status line", async () => {
    restore = stubViewport(1440);
    serve();
    const { container } = await renderApp("/");
    const menu = await screen.findByRole("navigation", { name: "Main" });
    expect(await within(menu).findByRole("link", { name: "Waiting for you 1 item" })).toHaveAttribute("href", "/inbox");
    const left = screen.getByRole("complementary", { name: "Projects and tasks" });
    const needs = await within(left).findByRole("region", { name: "Waiting for you" }); // its name says no number again
    expect(await within(needs).findByRole("link", { name: /Add billing tables/ })).toBeInTheDocument();
    expect(screen.queryByRole("contentinfo")).toBeNull();
    await expectAccessible(container);
  });

  it("keeps the agents' queue and the old view in the user menu", async () => {
    restore = stubViewport(1440);
    serve();
    const user = userEvent.setup();
    await renderApp("/");
    await user.click(await screen.findByRole("button", { name: /User menu/ }));
    const menu = screen.getByRole("region", { name: /User menu/ });
    expect(within(menu).getByRole("link", { name: "Agents' queue" })).toHaveAttribute("href", "/queues");
    expect(within(menu).getByRole("link", { name: "Back to the old view" })).toBeInTheDocument();
  });

  it("draws the count as a figure, not a tinted badge", () => {
    expect([decl(".nav-count", "background"), decl(".nav-count", "color")]).toEqual([undefined, "var(--text)"]);
    expect(decl(".nav-count", "font-variant-numeric")).toBe("tabular-nums");
    // The app's one "needs you" sign when the left panel is folded or on a phone: a heavier figure, still no fill.
    const shell = ":is(.wb-rail, .tab-link) .nav-count";
    expect([decl(shell, "color"), decl(shell, "font-weight"), decl(shell, "background")]).toEqual(["var(--attention-text)", "var(--weight-strong)", undefined]);
  });
});

describe("a row of the left list (criterion 3)", () => {
  it("says the project first, so a long step is what is cut, and has all of it at the pointer", async () => {
    restore = stubViewport(1440);
    serve();
    await renderApp("/");
    const working = await screen.findByRole("region", { name: "Agents at work" });
    const row = within(working).getByRole("link", { name: /Apple Pay/ });
    expect(row.querySelector(".wb-row-note")).toHaveTextContent(/^Alpha · Button$/);
    expect(row).toHaveAttribute("title", "Apple Pay\nAlpha · Button");
  });

  it("leads to the agents' queue under the groups, with nothing at work and nothing next too", async () => {
    restore = stubViewport(1440);
    serve();
    server.use(http.get("/api/agent-queues", () => json({ ...queues, running: [] })));
    await renderApp("/");
    const left = await screen.findByRole("complementary", { name: "Projects and tasks" });
    expect(await within(left).findByRole("link", { name: "Agents' queue" })).toHaveAttribute("href", "/queues");
  });

  it("is a title and one meta line; its kind is a sign with a hidden word", async () => {
    restore = stubViewport(1440);
    serve();
    await renderApp("/");
    const left = await screen.findByRole("complementary", { name: "Projects and tasks" });
    const row = await within(left).findByRole("link", { name: /^Decision\W+Add billing tables.*Alpha$/ });
    expect(within(row).getByText(/Decision/)).toHaveClass("visually-hidden");
    expect(row.querySelectorAll("svg")).toHaveLength(1);
    expect(row.querySelectorAll(".wb-row-title, .wb-row-note")).toHaveLength(2);
    expect(row.children).toHaveLength(3); // the title, the sign, the meta line
    expect(row).toHaveAttribute("title", "Decision: Add billing tables\nAlpha"); // a cut title is whole at the pointer
    for (const line of [".wb-row-title", ".wb-row-note"]) expect([line, decl(line, "white-space"), decl(line, "text-overflow")]).toEqual([line, "nowrap", "ellipsis"]);
    // A heading of a group is its words.
    for (const h of within(left).getAllByRole("heading", { level: 2 })) expect(h.querySelector("svg")).toBeNull();
  });
});

describe("tabs, rail and header are quiet (criterion 4)", () => {
  it("marks the current tab and section by a fill and a heavier word, seen in forced colours too", () => {
    for (const [place, word] of [[".wb-rail a[aria-current]", ".wb-rail a[aria-current]"], [".wb-tab[data-current]", ".wb-tab[data-current] a"]] as const) {
      expect([decl(place, "background"), decl(word, "font-weight")]).toEqual(["var(--action-fill)", "var(--weight-strong)"]);
    }
  });

  it("shows a tab's close button on the current tab, and elsewhere at the pointer and the focus", () => {
    expect(decl(".wb-tab:not([data-current], :hover, :focus-within) .wb-tab-close", "opacity", "(hover: hover) and (pointer: fine)")).toBe("0");
    expect(decl(".wb-tab-close", "border-radius")).toBe("var(--radius-sm)");
  });

  it("names the Overview's tab by its word alone", async () => {
    restore = stubViewport(1440);
    serve();
    await renderApp("/");
    const tabs = await screen.findByRole("navigation", { name: "Open tasks" });
    expect(within(tabs).getByRole("link", { name: "Overview" }).querySelector("svg")).toBeNull();
  });

  it("opens and folds the panels by plain buttons: the panel itself shows that it is open", async () => {
    restore = stubViewport(1440);
    serve();
    await renderApp("/");
    const left = await screen.findByRole("button", { name: "Left panel (Alt+1)" });
    expect(left).toHaveAttribute("aria-expanded", "true");
    expect(left).not.toHaveAttribute("aria-pressed");
    await userEvent.click(left);
    await waitFor(() => expect(left).toHaveAttribute("aria-expanded", "false"));
  });

  it("lifts the user menu like everything that floats, with no lines inside", () => {
    expect([decl(".user-menu-panel", "border"), decl(".user-menu-panel", "box-shadow")]).toEqual(["1px solid var(--overlay-edge)", "var(--shadow-float)"]);
    expect(looks([".user-menu-who", ".user-menu-fields"])).toEqual([]);
  });
});

describe("the phone, the tablet and the Mini App (criterion 5)", () => {
  it("marks the current tab of the bar as the rail does", () => {
    expect(decl(".tab-link[aria-current]::before", "background")).toBe("var(--action-fill)");
    expect(decl(".tab-link[aria-current]", "font-weight")).toBe("var(--weight-strong)");
    expect(decl(".tab-link[aria-current]", "box-shadow")).toBeUndefined();
    expect(decl(".tab-link[aria-current]:not(:focus-visible)", "outline", FORCED)).toMatch(/Highlight/);
  });

  it("draws the drawer as what floats", () => {
    const drawer = '.shell[data-panel="drawer"] .context-panel';
    expect([decl(drawer, "border"), decl(drawer, "box-shadow")]).toEqual(["1px solid var(--overlay-edge)", "var(--shadow-float)"]);
  });
});

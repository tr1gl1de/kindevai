// KIN-685 (epic KIN-671, docs/design/calm-ui.md): the board and the side panels in the calm language. jsdom has no
// layout, so the feature sheets are read as the contract for what cannot be rendered.
import { QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { parse, type Rule } from "postcss";
import { I18nextProvider } from "react-i18next";
import { MemoryRouter } from "react-router";
import { describe, expect, it } from "vitest";
import type { Board, IssueCard } from "../api/types";
import { createQueryClient } from "../app/queryClient";
import { BoardView } from "../features/tracker/board/BoardView";
import { boardFixture, card } from "../features/tracker/board/fixtures";
import { NO_FILTERS } from "../features/tracker/board/model";
import { RESTRICTED } from "../features/tracker/youtrack/model";
import { createI18n, loadFullCatalogue } from "../i18n";

const src = join(dirname(fileURLToPath(import.meta.url)), "..");
const SHEETS = [
  "features/tracker/tracker.css",
  "features/tracker/settings.css",
  "features/trackeractions/trackeractions.css",
  "features/artifacts/artifacts.css",
  "features/autonomy/autonomy.css",
  "features/thinking/thinking.css",
  "features/palette/palette.css",
  "features/request/request.css",
];
const sheets = Object.fromEntries(
  SHEETS.map((path) => {
    const rules: { selectors: string[]; decls: Record<string, string> }[] = [];
    parse(readFileSync(join(src, path), "utf8")).walkRules((r: Rule) => {
      const decls: Record<string, string> = {};
      r.walkDecls((d) => void (decls[d.prop] = d.value));
      rules.push({ selectors: r.selectors.map((s) => s.replace(/\s+/g, " ")), decls });
    });
    return [path, rules];
  }),
);
const of = (sheet: string, selector: string) =>
  Object.assign({}, ...sheets[sheet]!.filter((r) => r.selectors.includes(selector)).map((r) => r.decls)) as Record<string, string>;
/** The borders a selector draws: a transparent one is kept for forced colours and draws nothing. */
const lines = (sheet: string, selector: string) =>
  Object.entries(of(sheet, selector)).filter(([p, v]) => /^border(-top|-bottom|-block|-left|-inline-start)?(-width|-color)?$/.test(p) && !/^0|transparent|none/.test(v));

async function cards(issues: IssueCard[]) {
  const board: Board = boardFixture({ issues });
  const i18n = await createI18n({ lng: "en" });
  await loadFullCatalogue(i18n);
  const r = render(
    <QueryClientProvider client={createQueryClient()}>
      <I18nextProvider i18n={i18n}>
        <MemoryRouter>
          <BoardView projectId="p1" board={board} filters={NO_FILTERS} editable filtered={false} settled work={new Map()} onHold={() => {}} />
        </MemoryRouter>
      </I18nextProvider>
    </QueryClientProvider>,
  );
  return [...r.container.querySelectorAll<HTMLElement>("li.board-card")];
}

const everything = card({
  id: "c1", columnId: "todo", title: "Charge saved cards", priority: "high", labelIds: ["l-ui"], estimateMinutes: 90,
  blocks: ["DEMO-9"], assignee: "user:u2", assigneeName: "anna.k",
});

describe("criterion 1: a card is its title, one sign and one short meta line", () => {
  it("says the title first and keeps the key visible in the single meta line", async () => {
    const [c] = await cards([everything]);
    expect(c!.firstElementChild).toContainElement(within(c!).getByRole("heading", { level: 3 }));
    expect(c!.querySelectorAll(".board-card-meta")).toHaveLength(1);
    expect(c!.querySelector(".board-card-meta .board-card-key")).toHaveTextContent("DEMO-1");
  });

  it("leaves labels and the estimate to the card's own page", async () => {
    const [c] = await cards([everything]);
    expect(within(c!).queryByText("ui")).not.toBeInTheDocument();
    expect(c).not.toHaveTextContent("Estimate");
  });

  it("keeps the mark of an issue with restricted visibility", async () => {
    const [c] = await cards([card({ ...everything, labelIds: [RESTRICTED, "l-ui"] })]);
    expect(within(c!).getByText("Limited visibility")).toBeInTheDocument();
    expect(c!.querySelector(".board-card-meta")!.children).toHaveLength(3);
  });

  it("holds at most three facts in the meta line: the key and two more", async () => {
    const [full, quiet] = await cards([everything, card({ id: "c2", columnId: "todo", blocks: ["DEMO-9"], relations: { blocks: 1 } })]);
    expect(full!.querySelector(".board-card-meta")!.children).toHaveLength(3);
    expect(within(full!).getByText("High")).toBeInTheDocument();
    expect(within(full!).getByText("Assigned to anna.k")).toBeInTheDocument();
    expect(quiet).toHaveTextContent("Links: blocks 1");
  });

  it("keeps the title to two lines", () => {
    expect(of("features/tracker/tracker.css", ".board-card-name")["-webkit-line-clamp"]).toBe("2");
  });

  // The open-card link reaches --space-12 below the title; the card's gap alone would let the next line cover it.
  it("keeps the open-card link's lower hit area clear of what follows", () => {
    expect(of("features/tracker/tracker.css", ".board-card-open")["margin-block"]).toBe("calc(-1 * var(--space-12))");
    expect(of("features/tracker/tracker.css", ".board-card").gap).toBe("var(--space-8)");
    expect(of("features/tracker/tracker.css", ".board-card-title").margin).toBe("0 0 var(--space-4)");
  });

  it("has columns without a frame and cards on the card ground", () => {
    expect(lines("features/tracker/tracker.css", ".board-column")).toEqual([]);
    expect(of("features/tracker/tracker.css", ".board-card").background).toBe("var(--card-ground)");
    expect(of("features/tracker/tracker.css", ".board-card")["border-radius"]).toBe("var(--radius-lg)");
  });

  it("says a column over its limit without a pill or a second line", () => {
    const count = of("features/tracker/tracker.css", '.board-column-count[data-wip="over"]');
    expect([count["border-radius"], count.border]).toEqual([undefined, undefined]);
    expect(lines("features/tracker/tracker.css", '.page-section[data-wip="over"] > .board-column-head')).toEqual([]);
  });
});

describe("criterion 2: no box in a box, no lines between rows", () => {
  it.each([
    ["features/artifacts/artifacts.css", ".file-card"],
    ["features/artifacts/artifacts.css", ".share-links"],
    ["features/trackeractions/trackeractions.css", ".tracker-row"],
    ["features/autonomy/autonomy.css", ".autonomy-preview"],
    ["features/autonomy/autonomy.css", ".autonomy-question"],
    ["features/autonomy/autonomy.css", ".autonomy-bypass-means"],
    ["features/thinking/thinking.css", ".thinking-text"],
    ["features/request/request.css", ".request-next"],
    ["features/request/request.css", ".draft-left"],
    ["features/tracker/tracker.css", ".issue-comment"],
    ["features/tracker/tracker.css", ".issue-history li"],
    ["features/tracker/settings.css", ".tracker-column + .tracker-column"],
    ["features/tracker/settings.css", ".tracker-columns"],
  ])("%s %s draws no line", (sheet, selector) => {
    expect(lines(sheet, selector)).toEqual([]);
  });

  it("puts raw words in a well", () => {
    expect(of("features/trackeractions/trackeractions.css", ".tracker-text").background).toBe("var(--well)");
    expect(of("features/request/request.css", ".draft-left").background).toBe("var(--well)");
    expect(of("features/artifacts/artifacts.css", ".artifact-text").background).toBe("var(--well)");
  });

  it("parts the autonomy sections by space", () => {
    expect(of("features/autonomy/autonomy.css", ".autonomy-cards").gap).toBe("var(--gap-section)");
  });

  it("has no autonomy choice drawn as a box", () => {
    expect(of("features/autonomy/autonomy.css", ".autonomy-choice")).toEqual({});
  });
});

describe("criterion 3: the move button and menu stay beside the card", () => {
  it("offers the drag handle and the actions menu on every editable card", async () => {
    const [c] = await cards([everything]);
    expect(within(c!).getByRole("button", { name: "Move DEMO-1" })).toBeInTheDocument();
    expect(within(c!).getByRole("button", { name: "Actions for DEMO-1" })).toBeInTheDocument();
    expect(screen.getByRole("list", { name: "To do" })).toContainElement(c!);
  });
});

describe("criterion 2: the palette", () => {
  it("draws no icon on every row of one kind", () => {
    const palette = readFileSync(join(src, "features/palette/Palette.tsx"), "utf8");
    expect(palette).not.toMatch(/icon: <NavIcon page="(tasks|projects|machines)" \/>/);
  });
});

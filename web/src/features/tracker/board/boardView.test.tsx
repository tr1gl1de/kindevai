// KIN-458: the form of a new card is held by the board, not by its column — it follows the board it was opened on.
import { QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { I18nextProvider } from "react-i18next";
import { MemoryRouter } from "react-router";
import { describe, expect, it } from "vitest";
import type { Board } from "../../../api/types";
import { createQueryClient } from "../../../app/queryClient";
import { createI18n, loadFullCatalogue } from "../../../i18n";
import { BoardView } from "./BoardView";
import { boardFixture, column } from "./fixtures";
import { NO_FILTERS } from "./model";

const noWork = new Map();

/** The board with the form of a new card for "In progress" open; view() renders the same tree with other props. */
async function renderBoard(board: Board) {
  const client = createQueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  const i18n = await createI18n({ lng: "en" });
  await loadFullCatalogue(i18n);
  const view = (b: Board, projectId = "p1", editable = true) => (
    <QueryClientProvider client={client}>
      <I18nextProvider i18n={i18n}>
        <MemoryRouter>
          <BoardView projectId={projectId} board={b} filters={NO_FILTERS} editable={editable} filtered={false} settled work={noWork} onHold={() => {}} />
        </MemoryRouter>
      </I18nextProvider>
    </QueryClientProvider>
  );
  const r = render(view(board));
  const user = userEvent.setup();
  await user.click(screen.getByRole("button", { name: "Add card to In progress" }));
  expect(await screen.findByRole("dialog", { name: "New card in “In progress”" })).toBeInTheDocument();
  return { view, r };
}

describe("the form of a new card on the board", () => {
  it("closes when the board shows another project", async () => {
    const { view, r } = await renderBoard(boardFixture());
    r.rerender(view(boardFixture({ projectId: "p2" }), "p2"));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  it("closes when a poll brings a board without its column", async () => {
    const { view, r } = await renderBoard(boardFixture());
    const without = boardFixture();
    r.rerender(view({ ...without, columns: without.columns.filter((c) => c.id !== "doing"), issues: without.issues.filter((c) => c.columnId !== "doing") }));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  it("closes when its column becomes a done column", async () => {
    const { view, r } = await renderBoard(boardFixture());
    const done = boardFixture();
    r.rerender(view({ ...done, columns: done.columns.map((c) => (c.id === "doing" ? column({ ...c, category: "done" }) : c)) }));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  it("closes when the board becomes read-only", async () => {
    const { view, r } = await renderBoard(boardFixture());
    r.rerender(view(boardFixture(), "p1", false));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  it("follows a renamed column", async () => {
    const { view, r } = await renderBoard(boardFixture());
    const renamed = boardFixture();
    r.rerender(view({ ...renamed, columns: renamed.columns.map((c) => (c.id === "doing" ? { ...c, name: "Doing" } : c)) }));
    expect(screen.getByRole("dialog", { name: "New card in “Doing”" })).toBeInTheDocument();
  });
});

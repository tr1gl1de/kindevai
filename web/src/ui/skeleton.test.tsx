// KIN-161: layout-matching skeletons replace the plain "Loading…" text while data is pending.
import { screen } from "@testing-library/react";
import { http, HttpResponse, delay } from "msw";
import { describe, expect, it } from "vitest";
import { expectAccessible, renderApp, renderWithI18n } from "../test/render";
import { json, owner, server } from "../test/msw";
import { DataTable } from "./DataTable";
import { Loading } from "./feedback";
import { Skeleton } from "./Skeleton";

const blocks = (root: HTMLElement) => root.querySelectorAll(".skeleton-block");

describe("Skeleton", () => {
  it("marks the placeholder busy, names it for screen readers and hides the shapes", async () => {
    const { container } = await renderWithI18n(<Skeleton variant="card" />);
    const busy = container.querySelector("[aria-busy='true']");
    expect(busy).toBeInTheDocument();
    expect(busy).toHaveTextContent("Loading…");
    expect(screen.queryByRole("status")).toBeNull(); // several skeletons on a page must not each announce
    for (const b of blocks(container)) expect(b.closest("[aria-hidden='true']")).not.toBeNull();
    await expectAccessible(container);
  });

  it("never offers a focus stop or a heading while loading", async () => {
    const { container } = await renderWithI18n(<Skeleton variant="page" />);
    expect(container.querySelector("[tabindex], h1, h2, h3, button, a")).toBeNull();
  });

  it("draws as many text lines, tiles and table rows as asked", async () => {
    const lines = await renderWithI18n(<Skeleton variant="text" lines={4} />);
    expect(lines.container.querySelectorAll(".skeleton-line")).toHaveLength(4);
    const tiles = await renderWithI18n(<Skeleton variant="tile" count={3} />);
    expect(tiles.container.querySelectorAll(".skeleton-tile")).toHaveLength(3);
    const table = await renderWithI18n(<Skeleton variant="table" rows={6} columns={4} />);
    expect(table.container.querySelectorAll(".skeleton-row")).toHaveLength(6);
    expect(table.container.querySelectorAll(".skeleton-row:first-child .skeleton-cell")).toHaveLength(4);
  });

  it("speaks in Russian too", async () => {
    const { container } = await renderWithI18n(<Skeleton />, "ru");
    expect(container).toHaveTextContent("Загрузка…");
  });

  it("is what Loading shows without a label, and a labelled Loading keeps its message", async () => {
    const plain = await renderWithI18n(<Loading />);
    expect(blocks(plain.container).length).toBeGreaterThan(0);
    const labelled = await renderWithI18n(<Loading label="Signing in…" />);
    expect(labelled.container).toHaveTextContent("Signing in…");
  });

  it("fills a pending data table with skeleton rows matching its columns", async () => {
    const { container } = await renderWithI18n(
      <DataTable
        caption="Runners"
        rows={undefined}
        rowKey={(r: { id: string }) => r.id}
        columns={[
          { key: "a", header: "A", render: () => "" },
          { key: "b", header: "B", render: () => "" },
        ]}
      />,
    );
    expect(container.querySelector(".skeleton[data-variant='table']")).toBeInTheDocument();
    expect(container.querySelectorAll(".skeleton-row:first-child .skeleton-cell")).toHaveLength(2);
  });
});

describe("pages while their data is pending", () => {
  it("shows a skeleton, not a Loading… line, on a list page", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/tasks", async () => {
        await delay("infinite");
        return HttpResponse.json([]);
      }),
    );
    const { container } = await renderApp("/tasks");
    expect(await screen.findByRole("heading", { level: 1 })).toBeInTheDocument();
    expect(container.querySelector("main [aria-busy='true'] .skeleton-block")).not.toBeNull();
  });

  it("shows the overview's KPI tiles as shared skeleton shapes while it loads", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/overview", async () => {
        await delay("infinite");
        return HttpResponse.json({});
      }),
    );
    const { container } = await renderApp("/");
    await screen.findByRole("heading", { level: 1 });
    expect(container.querySelectorAll("main [aria-busy='true'] .skeleton-tile .skeleton-block").length).toBeGreaterThan(0);
    expect(screen.queryByText("Loading…", { ignore: ".visually-hidden" })).toBeNull();
  });
});

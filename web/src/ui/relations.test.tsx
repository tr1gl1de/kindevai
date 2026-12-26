// KIN-689: what a task is linked with: the tree of its neighbours and the count for a row.
import { readFileSync } from "node:fs";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { useState, type ReactElement } from "react";
import { describe, expect, it } from "vitest";
import { expectAccessible, renderWithI18n } from "../test/render";
import { RelationCount } from "./RelationCount";
import { RelationTree, type RelationNode } from "./RelationTree";

const css = readFileSync("src/styles/relations.css", "utf8").replace(/\/\*[\s\S]*?\*\//g, "");
const node = (n: number, over: Partial<RelationNode> = {}): RelationNode => ({ id: `KIN-${n}`, title: `Task ${n}`, to: `/issues/KIN-${n}`, state: "Open", ...over });
const self = { id: "KIN-5", title: "This one" };
const show = (ui: ReactElement, lang: "en" | "ru" = "en") => renderWithI18n(<MemoryRouter>{ui}</MemoryRouter>, lang);

describe("RelationTree", () => {
  it("reads as a list: what comes before the task, the task, what follows, each by its kind and state", async () => {
    const { container } = await show(
      <RelationTree self={self} parent={node(1)} blockedBy={[node(2, { tone: "success", state: "Done" })]} blocks={[node(6)]} subtasks={[node(7)]} related={[node(8)]} />,
    );
    const tree = screen.getByRole("list", { name: "Links of KIN-5" });
    expect([...tree.children].map((li) => li.textContent)).toEqual([
      "ParentKIN-1 Task 1Open", "Blocked byKIN-2 Task 2Done", "This task: KIN-5 This one", "BlocksKIN-6 Task 6Open", "SubtasksKIN-7 Task 7Open", "RelatedKIN-8 Task 8Open",
    ]);
    expect(tree.children[2]).toHaveAttribute("aria-current", "true");
    expect(within(screen.getByRole("list", { name: "Blocked by" })).getAllByRole("listitem")).toHaveLength(1);
    await expectAccessible(container);
  });

  it("reads in Russian", async () => {
    const { container } = await show(<RelationTree self={self} parent={node(1)} blockedBy={[node(2)]} blocks={[node(3)]} subtasks={[node(4)]} related={[node(6)]} />, "ru");
    expect(screen.getByRole("list", { name: "Связи KIN-5" })).toHaveTextContent("Эта задача: KIN-5");
    for (const name of ["Родитель", "Ждёт", "Блокирует", "Подзадачи", "Связаны"]) expect(screen.getByRole("list", { name })).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("draws nothing without links, and no empty kinds", async () => {
    const { container, unmount } = await show(<RelationTree self={self} blocks={[]} />);
    expect(container).toBeEmptyDOMElement();
    unmount();
    await show(<RelationTree self={self} blocks={[node(6)]} />);
    expect(screen.queryByText("Blocked by")).not.toBeInTheDocument();
  });

  it("walks the linked tasks by keyboard; a task without an address is plain text, another site opens apart", async () => {
    const user = userEvent.setup();
    await show(<RelationTree self={self} blockedBy={[node(1), node(2, { to: undefined }), node(3, { to: undefined, href: "https://tracker.example.com/KIN-3" })]} />);
    await user.tab();
    expect(screen.getByRole("link", { name: "KIN-1 Task 1" })).toHaveFocus();
    expect(screen.getByRole("link", { name: "KIN-1 Task 1" })).toHaveAttribute("href", "/issues/KIN-1");
    await user.tab();
    expect(screen.getByRole("link", { name: "KIN-3 Task 3" })).toHaveFocus();
    expect(screen.getByRole("link", { name: "KIN-3 Task 3" })).toHaveAttribute("target", "_blank");
    expect(screen.queryByRole("link", { name: /KIN-2/ })).not.toBeInTheDocument();
  });

  it("folds a long list behind “N more” and keeps the focus on the button", async () => {
    const user = userEvent.setup();
    await show(<RelationTree self={self} subtasks={Array.from({ length: 9 }, (_, i) => node(10 + i))} />);
    const list = screen.getByRole("list", { name: "Subtasks" });
    expect(within(list).getAllByRole("listitem")).toHaveLength(5);
    const more = screen.getByRole("button", { name: "4 more: Subtasks" });
    expect(more).toHaveAttribute("aria-expanded", "false");
    more.focus();
    await user.keyboard("{Enter}");
    expect(within(list).getAllByRole("listitem")).toHaveLength(9);
    expect(screen.getByRole("button", { name: "Show fewer: Subtasks" })).toHaveFocus();
    await user.keyboard("{Enter}");
    expect(within(list).getAllByRole("listitem")).toHaveLength(5);
  });

  it("never folds away a task that failed or waits for a person", async () => {
    const user = userEvent.setup();
    const tones: Partial<Record<number, Partial<RelationNode>>> = { 20: { tone: "danger", state: "Failed" }, 25: { tone: "warning", state: "Waits for you" } };
    await show(<RelationTree self={self} subtasks={Array.from({ length: 30 }, (_, i) => node(i + 1, tones[i + 1]))} />);
    const ids = () => within(screen.getByRole("list", { name: "Subtasks" })).getAllByRole("link").map((a) => a.textContent!.split(" ")[0]);
    expect(ids()).toEqual(["KIN-1", "KIN-2", "KIN-3", "KIN-20", "KIN-25"]);
    await user.click(screen.getByRole("button", { name: "25 more: Subtasks" }));
    expect(ids()).toHaveLength(30);
  });

  it("shows every loud task though they are more than the fold holds, and counts only the hidden", async () => {
    await show(<RelationTree self={self} subtasks={Array.from({ length: 10 }, (_, i) => node(i + 1, i < 3 ? {} : { tone: "danger", state: "Failed" }))} />);
    expect(within(screen.getByRole("list", { name: "Subtasks" })).getAllByRole("link")).toHaveLength(7);
    expect(screen.getByRole("button", { name: "3 more: Subtasks" })).toBeInTheDocument();
  });

  it("starts folded for another task in the same place", async () => {
    const user = userEvent.setup();
    const many = Array.from({ length: 9 }, (_, i) => node(10 + i));
    function Place() {
      const [id, setId] = useState("KIN-5");
      return <><button type="button" onClick={() => setId("KIN-6")}>next</button><RelationTree self={{ id, title: "T" }} subtasks={many} /></>;
    }
    await show(<Place />);
    await user.click(screen.getByRole("button", { name: "4 more: Subtasks" }));
    await user.click(screen.getByRole("button", { name: "next" }));
    expect(screen.getByRole("button", { name: "4 more: Subtasks" })).toHaveAttribute("aria-expanded", "false");
  });

  it("folds nothing to save one row", async () => {
    await show(<RelationTree self={self} subtasks={Array.from({ length: 6 }, (_, i) => node(10 + i))} />);
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
    expect(within(screen.getByRole("list", { name: "Subtasks" })).getAllByRole("listitem")).toHaveLength(6);
  });

  it("tells a state by one dot whose shape differs, and in words where a person is needed", async () => {
    const { container } = await show(
      <RelationTree self={self} blocks={[node(1), node(2, { tone: "info", state: "Running" }), node(3, { tone: "success", state: "Done" }), node(4, { tone: "warning", state: "Waits for you" }), node(5, { tone: "danger", state: "Failed" })]} />,
    );
    const rows = within(screen.getByRole("list", { name: "Blocks" })).getAllByRole("listitem");
    expect(rows.map((r) => [...r.querySelectorAll(".relation-dot")].map((d) => d.getAttribute("data-tone")))).toEqual([["neutral"], ["info"], ["success"], ["warning"], ["danger"]]);
    expect(["Open", "Running", "Done"].map((w) => screen.getByText(w).classList.contains("visually-hidden"))).toEqual([true, true, true]);
    expect(["Waits for you", "Failed"].map((w) => screen.getByText(w).classList.contains("visually-hidden"))).toEqual([false, false]);
    expect(container.querySelector("svg")).toBeNull();
    expect(css).toMatch(/\.relation-dot\[data-tone="info"\] \{[^}]*linear-gradient/); // half full: goes on
    expect(css).toMatch(/\.relation-dot:is\(\[data-tone="success"\], \[data-tone="warning"\], \[data-tone="danger"\]\) \{[^}]*border-width/); // full
  });

  it("has a place for a screen's own action in a row", async () => {
    await show(<RelationTree self={self} blocks={[node(1)]} action={(n, kind) => <button type="button">{`${kind} ${n.id}`}</button>} />);
    expect(within(screen.getByRole("list", { name: "Blocks" })).getByRole("button", { name: "blocks KIN-1" })).toBeInTheDocument();
  });

  it("joins the tasks by thin lines of --field-edge and gives a row the height of a control", () => {
    expect(css).toMatch(/\.relation-tree > li::before \{[^}]*1px solid var\(--field-edge\)/);
    expect(css).toMatch(/\.relation-node \{[^}]*min-height: var\(--control-h\)/);
    expect(css).toMatch(/\.relation-node > a \{[^}]*min-height: var\(--control-h\)/);
  });
});

describe("RelationCount", () => {
  it("shows an icon and a number, and says the whole to a screen reader", async () => {
    const { container } = await show(<RelationCount parent blockedBy={2} blocks={1} subtasks={{ done: 1, total: 3 }} />);
    expect(screen.getByText("7")).toHaveAttribute("aria-hidden", "true");
    const words = "Links: has a parent, blocked by 2, blocks 1, subtasks done 1 of 3";
    expect(screen.getByText(words)).toHaveClass("visually-hidden");
    expect(container.querySelector(".relation-count")).toHaveAttribute("title", words);
    expect(container.querySelectorAll("svg")).toHaveLength(1);
    await expectAccessible(container);
  });

  it("reads in Russian", async () => {
    await show(<RelationCount blockedBy={2} subtasks={{ done: 0, total: 4 }} />, "ru");
    expect(screen.getByText("6")).toBeInTheDocument();
    expect(screen.getByText("Связи: ждёт задач: 2, подзадач готово: 0 из 4")).toBeInTheDocument();
  });

  it("draws nothing when there is nothing to count", async () => {
    const { container } = await show(<RelationCount blockedBy={0} subtasks={{ done: 0, total: 0 }} />);
    expect(container).toBeEmptyDOMElement();
  });
});

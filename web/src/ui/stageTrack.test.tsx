// KIN-689: where a task is, in one line, and in short for a row.
import { readFileSync } from "node:fs";
import { screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { expectAccessible, renderWithI18n } from "../test/render";
import { StageTrack, STAGES, type Stage, type StageState } from "./StageTrack";

const css = readFileSync("src/styles/relations.css", "utf8").replace(/\/\*[\s\S]*?\*\//g, "");
const items = () => within(screen.getByRole("list", { name: /^(Stages|Этапы)$/ })).getAllByRole("listitem");

describe("StageTrack", () => {
  it("lists the five stages, each told done, current or ahead in words", async () => {
    const { container } = await renderWithI18n(<StageTrack at="work" />);
    expect(items().map((li) => li.textContent)).toEqual(["Plan, done", "Approval, done", "Work", "Review, ahead", "Merge, ahead"]);
    expect(items().map((li) => li.getAttribute("aria-current"))).toEqual([null, null, "step", null, null]);
    await expectAccessible(container);
  });

  it("reads in Russian", async () => {
    const { container } = await renderWithI18n(<StageTrack at="review" state="needsYou" />, "ru");
    expect(items().map((li) => li.textContent)).toEqual(["План, готово", "Согласование, готово", "Работа, готово", "Проверка нужны вы", "Слияние, впереди"]);
    await expectAccessible(container);
  });

  it.each([["needsYou", "needs you", "warning"], ["failed", "failed", "danger"], ["stopped", "stopped", "neutral"]] as const)(
    "marks %s with a word and an icon, not with colour alone", async (state, word, tone) => {
      await renderWithI18n(<StageTrack at="approval" state={state} />);
      const current = items()[1]!;
      expect(within(current).getByText(word)).not.toHaveClass("visually-hidden");
      expect(current.querySelector("svg")).toHaveAttribute("data-tone", tone);
      expect(document.querySelectorAll("svg")).toHaveLength(1);
    });

  it("shows a finished task as five stages done, with none current", async () => {
    await renderWithI18n(<StageTrack at="done" state="failed" />);
    expect(items().every((li) => li.textContent!.endsWith(", done") && !li.hasAttribute("aria-current"))).toBe(true);
    expect(screen.queryByText("failed")).not.toBeInTheDocument();
  });

  it("stays one line in a narrow place: never wraps or scrolls, and only the name that matters is seen", () => {
    expect(css).toMatch(/\.stage-track \{[^}]*container: stage-track \/ inline-size/);
    expect(css).toMatch(/\.stage-track > ol \{[^}]*display: flex/);
    expect(css).toMatch(/@container stage-track \(max-width: [\d.]+rem\) \{\s*\.stage-track > ol > li:not\(\[data-shown\]\) > \.stage-name \{[^}]*clip-path/);
    expect(css).not.toMatch(/flex-wrap: wrap|overflow(-x)?: (auto|scroll)/);
  });

  it("draws nothing for a stage it does not know, and takes an unknown state for an ordinary one", async () => {
    const odd = "deploy" as Stage;
    const { container, unmount } = await renderWithI18n(<><StageTrack at={odd} /><StageTrack compact at={odd} /></>);
    expect(container).toBeEmptyDOMElement();
    unmount();
    await renderWithI18n(<><StageTrack at="work" state={"frozen" as StageState} /><StageTrack compact at="work" state={"frozen" as StageState} /></>);
    expect(items()[2]).toHaveTextContent(/^Work$/);
    expect(screen.getByText("3/5 · Work")).toBeInTheDocument();
    expect(document.querySelector("svg")).toBeNull();
  });

  it("gives the whole name of the current stage to a pointer, where it may be cut", async () => {
    await renderWithI18n(<StageTrack at="approval" />, "ru");
    expect(screen.getByTitle("Согласование")).toHaveClass("stage-name");
    expect(items().filter((li) => li.querySelector("[title]"))).toHaveLength(1);
  });

  it("has a short form for a row: segments, the count and the stage", async () => {
    const { container } = await renderWithI18n(<StageTrack compact at="review" />);
    expect(screen.getByText("4/5 · Review")).toHaveAttribute("aria-hidden", "true");
    expect(screen.getByText("Stage 4 of 5: Review")).toHaveClass("visually-hidden");
    expect([...container.querySelectorAll(".stage-segments > i")].map((i) => i.getAttribute("data-is"))).toEqual(["done", "done", "done", "current", "ahead"]);
    expect(container.querySelectorAll(".stage-segments > i")).toHaveLength(STAGES.length);
    expect(screen.queryByRole("list")).not.toBeInTheDocument();
    await expectAccessible(container);
  });

  it("says in the short form what is wrong, and that all is done", async () => {
    const { container, unmount } = await renderWithI18n(<StageTrack compact at="work" state="failed" />, "ru");
    expect(screen.getByText("3/5 · Работа, сбой")).toBeInTheDocument();
    expect(screen.getByText("Этап 3 из 5: Работа, сбой")).toBeInTheDocument();
    expect(container.querySelector("svg")).toHaveAttribute("data-tone", "danger");
    unmount();
    await renderWithI18n(<StageTrack compact at="done" />);
    expect(screen.getByText("5/5 · Done")).toBeInTheDocument();
    expect(screen.getByText("All 5 stages are done")).toBeInTheDocument();
  });
});

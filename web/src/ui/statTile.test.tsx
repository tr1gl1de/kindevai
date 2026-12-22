// KIN-339: one figure with its name and its change, on the Overview and on a project's page.
import { screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { expectAccessible, renderWithI18n } from "../test/render";
import { StatTile, StatTiles } from "./StatTile";

describe("StatTile", () => {
  it("is named by its label and says the change in words, not by colour alone", async () => {
    const { container } = await renderWithI18n(
      <StatTiles>
        <StatTile label="Merged" value="12" delta={{ text: "+3", vs: "vs last week", dir: 1, tone: "good" }} />
        <StatTile label="Failed" value="0" />
      </StatTiles>,
    );
    expect(within(screen.getByRole("list")).getAllByRole("listitem")).toHaveLength(2);
    expect(screen.getByRole("article", { name: "Merged" })).toHaveTextContent("Merged12Up: +3 vs last week");
    expect(screen.getByRole("article", { name: "Failed" }).textContent).toBe("Failed0");
    await expectAccessible(container);
  });

  it.each([[1, "Up: 3"], [-1, "Down: 3"], [0, "3"]] as const)("draws the direction %s as an icon and says it in words", async (dir, word) => {
    await renderWithI18n(<StatTiles><StatTile label="Merged" value="12" delta={{ text: "3", vs: "vs last week", dir, tone: "neutral" }} /></StatTiles>);
    const arrow = screen.getByRole("article").querySelector(".delta-arrow")!;
    expect(arrow.querySelector("svg")).toHaveAttribute("aria-hidden", "true");
    expect(screen.getByRole("article")).toHaveTextContent(new RegExp(`^Merged12${word} vs last week$`));
  });

  it("wraps words that stand for a figure", async () => {
    await renderWithI18n(<StatTiles><StatTile label="Lead time" value="No merges yet" words /></StatTiles>);
    expect(screen.getByText("No merges yet")).toHaveClass("stat-words");
  });
});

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
    expect(screen.getByRole("article", { name: "Merged" })).toHaveTextContent("Merged12▲+3 vs last week");
    expect(screen.getByRole("article", { name: "Failed" }).textContent).toBe("Failed0");
    await expectAccessible(container);
  });

  it("wraps words that stand for a figure", async () => {
    await renderWithI18n(<StatTiles><StatTile label="Lead time" value="No merges yet" words /></StatTiles>);
    expect(screen.getByText("No merges yet")).toHaveClass("stat-words");
  });
});

import { describe, expect, it } from "vitest";
import { find, MOST, score, type Entry } from "./search";

const entry = (label: string, hint?: string): Entry => ({ id: label, to: "/", label, hint });

describe("score", () => {
  it("needs every word of the query, in any order and case", () => {
    const e = entry("PAY-12 · Add card payments", "Payments");
    expect(score(e, "card PAY-12")).toBeGreaterThan(0);
    expect(score(e, "card refund")).toBe(0);
  });

  it("puts the start of the name before the start of a word, a part of a word and the hint", () => {
    const points = [entry("web shop"), entry("the web"), entry("cobweb"), entry("shop", "web")].map((e) => score(e, "web"));
    expect(points).toEqual([4, 3, 2, 1]);
  });

  it("finds Russian names with ё typed as е", () => {
    expect(score(entry("Учёт платежей"), "учет ПЛАТ")).toBeGreaterThan(0);
  });

  it("does not guess from scattered letters", () => {
    expect(score(entry("Settings"), "stg")).toBe(0);
  });

  it("finds nothing for an empty query", () => {
    expect(score(entry("Web"), "  ")).toBe(0);
  });
});

describe("find", () => {
  const many = Array.from({ length: 20 }, (_, i) => entry(`Task ${i}`));

  it("keeps the order of the groups and their first entries while nothing is typed", () => {
    const { groups, more } = find([{ name: "tasks", entries: many, first: 5 }, { name: "none", entries: [] }, { name: "pages", entries: [entry("Board")] }], " ");
    expect(groups.map((g) => [g.name, g.entries.length])).toEqual([["tasks", 5], ["pages", 1]]);
    expect(more).toBe(false);
  });

  it("searches what was not shown and puts the group with the best match first", () => {
    const { groups } = find([{ name: "tasks", entries: [entry("Fix the board")], first: 0 }, { name: "pages", entries: [entry("Board")] }], "board");
    expect(groups.map((g) => g.name)).toEqual(["pages", "tasks"]);
  });

  it("says when there are more matches than it shows", () => {
    const { groups, more } = find([{ name: "tasks", entries: many, first: 5 }], "task");
    expect(groups[0]?.entries).toHaveLength(MOST);
    expect(more).toBe(true);
  });
});

import { describe, expect, it } from "vitest";
import { boardFixture } from "./fixtures";
import {
  activeFilterCount,
  boardPath,
  columnCards,
  keyboardStep,
  moveRequest,
  moveTo,
  readFilters,
  wipState,
  writeFilters,
} from "./model";

const ids = (b = boardFixture(), col = "todo") => columnCards(b, col).map((c) => c.id);

describe("columnCards", () => {
  it("keeps the server's rank order of a column", () => {
    expect(ids()).toEqual(["c1", "c2", "c3"]);
    expect(ids(boardFixture(), "backlog")).toEqual([]);
  });
});

describe("moveRequest: the neighbours sent to POST /api/issues/{key}/move", () => {
  const b = boardFixture();
  it("names both neighbours of a spot in the middle", () => {
    // c3 to between c1 and c2
    expect(moveRequest(b, "c3", "todo", 1)).toEqual({ columnId: "todo", afterId: "c1", beforeId: "c2", version: 1 });
  });
  it("names only the card below at the top and only the card above at the end", () => {
    expect(moveRequest(b, "c3", "todo", 0)).toEqual({ columnId: "todo", beforeId: "c1", version: 1 });
    expect(moveRequest(b, "c1", "todo", 2)).toEqual({ columnId: "todo", afterId: "c3", version: 1 });
  });
  it("into another column: neighbours from that column, none in an empty one", () => {
    expect(moveRequest(b, "c1", "doing", 0)).toEqual({ columnId: "doing", beforeId: "c4", version: 1 });
    expect(moveRequest(b, "c1", "doing", 1)).toEqual({ columnId: "doing", afterId: "c4", version: 1 });
    expect(moveRequest(b, "c1", "backlog", 0)).toEqual({ columnId: "backlog", version: 1 });
  });
  it("clamps an index past the end and returns null for an unknown card", () => {
    expect(moveRequest(b, "c1", "doing", 9)).toEqual({ columnId: "doing", afterId: "c4", version: 1 });
    expect(moveRequest(b, "nope", "doing", 0)).toBeNull();
  });
});

describe("moveTo: the optimistic board", () => {
  it("places the card at the index and moves the column counts", () => {
    const b = moveTo(boardFixture(), "c1", "doing", 1);
    expect(ids(b, "doing")).toEqual(["c4", "c1"]);
    expect(ids(b, "todo")).toEqual(["c2", "c3"]);
    expect(b.columns.find((c) => c.id === "doing")?.count).toBe(2);
    expect(b.columns.find((c) => c.id === "todo")?.count).toBe(2);
  });
  it("reorders inside a column without changing counts", () => {
    const b = moveTo(boardFixture(), "c3", "todo", 0);
    expect(ids(b)).toEqual(["c3", "c1", "c2"]);
    expect(b.columns.find((c) => c.id === "todo")?.count).toBe(3);
  });
  it("does not change the board it was given", () => {
    const before = boardFixture();
    moveTo(before, "c1", "doing", 0);
    expect(ids(before)).toEqual(["c1", "c2", "c3"]);
  });
});

describe("keyboardStep: arrows while a card is picked up", () => {
  const b = boardFixture();
  const cols = b.columns.map((c) => c.id);
  it("Up/Down move inside the column (index among the other cards), stopping at the ends", () => {
    expect(keyboardStep(b, cols, { columnId: "todo", index: 1, cardId: "c2" }, "ArrowUp")).toEqual({ columnId: "todo", index: 0 });
    expect(keyboardStep(b, cols, { columnId: "todo", index: 0, cardId: "c2" }, "ArrowUp")).toEqual({ columnId: "todo", index: 0 });
    expect(keyboardStep(b, cols, { columnId: "todo", index: 2, cardId: "c2" }, "ArrowDown")).toEqual({ columnId: "todo", index: 2 });
  });
  it("Left/Right go to the next column, keeping the row where it exists", () => {
    // the picked card (c2, index 1 of todo) is still in the board: the target column gets one slot more
    expect(keyboardStep(b, cols, { columnId: "todo", index: 1, cardId: "c2" }, "ArrowRight")).toEqual({ columnId: "doing", index: 1 });
    expect(keyboardStep(b, cols, { columnId: "todo", index: 2, cardId: "c3" }, "ArrowLeft")).toEqual({ columnId: "backlog", index: 0 });
    expect(keyboardStep(b, cols, { columnId: "doing", index: 0, cardId: "c4" }, "ArrowRight")).toEqual({ columnId: "doing", index: 0 });
  });
});

describe("filters in the URL", () => {
  it("round-trips through the query string and leaves empty ones out", () => {
    const f = readFilters(new URLSearchParams("assignee=agent&label=l-ui&priority=high&blocked=true&q=login&x=1"));
    expect(f).toEqual({ assignee: "agent", label: "l-ui", priority: "high", blocked: true, q: "login" });
    expect(writeFilters(f, new URLSearchParams("x=1")).toString()).toBe("x=1&assignee=agent&label=l-ui&priority=high&blocked=true&q=login");
    expect(writeFilters(readFilters(new URLSearchParams("")), new URLSearchParams()).toString()).toBe("");
    expect(activeFilterCount(f)).toBe(5);
  });
  it("ignores an unknown priority and builds the API path", () => {
    expect(readFilters(new URLSearchParams("priority=urgent")).priority).toBe("");
    expect(boardPath("p 1", readFilters(new URLSearchParams("q=a b&blocked=true")))).toBe("/api/projects/p%201/board?blocked=true&q=a+b");
    expect(boardPath("p1", readFilters(new URLSearchParams()))).toBe("/api/projects/p1/board");
  });
});

describe("wipState", () => {
  it("warns over the limit only", () => {
    expect(wipState({ count: 2, wipLimit: 1 })).toBe("over");
    expect(wipState({ count: 1, wipLimit: 1 })).toBe("at");
    expect(wipState({ count: 0, wipLimit: 1 })).toBe("under");
    expect(wipState({ count: 9 })).toBe("none");
  });
});

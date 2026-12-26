// KIN-691: the API's link kind is the shown task's own role; ui/RelationTree names what the other one is to it.
import { describe, expect, it } from "vitest";
import { relationOf } from "./relationKind";

describe("the place of a link in the tree", () => {
  it.each([
    ["parent", "subtasks"],
    ["subtask", "parent"],
    ["blocked_by", "blockedBy"],
    ["blocks", "blocks"],
    ["relates", "related"],
    ["a newer kind", "related"],
    ["constructor", "related"],
  ])("turns %s into %s", (kind, place) => {
    expect(relationOf(kind)).toBe(place);
  });
});

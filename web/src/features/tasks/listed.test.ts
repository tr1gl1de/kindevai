import { QueryClient } from "@tanstack/react-query";
import { describe, expect, it } from "vitest";
import { keys, listedProject } from "./queries";

// KIN-579, KIN-627: a task still loading is known from a list read before, the Tasks page's pages included.
describe("the project of a listed task", () => {
  it("reads the plain lists and the pages of the task list", () => {
    const client = new QueryClient();
    client.setQueryData(keys.list({ projectId: "", state: "" }), { tasks: [{ id: "a", projectId: "p1" }] });
    client.setQueryData(keys.pages({ projectId: "", state: "", group: "waiting" }), { pageParams: ["", "c"], pages: [{ tasks: [] }, { tasks: [{ id: "old", projectId: "p2" }] }] });
    expect([listedProject(client, "a"), listedProject(client, "old"), listedProject(client, "x")]).toEqual(["p1", "p2", null]);
  });
});

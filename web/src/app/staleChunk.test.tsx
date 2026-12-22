// KIN-574: the notices' chunk does not load (the network went away first): old data still says so.
import { act, screen, waitFor } from "@testing-library/react";
import { http } from "msw";
import { describe, expect, it, vi } from "vitest";
import { apiError, json, owner, server } from "../test/msw";
import { renderApp } from "../test/render";

vi.mock("../ui/NoticeToasts", () => {
  throw new Error("chunk");
});

describe("without the notices' chunk", () => {
  it("still says the data may be out of date, with a way to read again", async () => {
    vi.spyOn(console, "error").mockImplementation(() => {});
    let down = false;
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/tasks", () => (down ? apiError(500, "internal") : json({ tasks: [], total: { ms: 0, status: "complete" } }))),
    );
    const { client } = await renderApp("/tasks");
    await screen.findByRole("heading", { level: 1 });
    await waitFor(() => expect(client.getQueryCache().getAll().some((q) => q.queryKey[0] === "tasks" && q.state.data)).toBe(true));
    await waitFor(() => expect(client.isFetching()).toBe(0));
    await act(async () => {
      down = true;
      await client.refetchQueries({ type: "active" });
    });
    expect(await screen.findByText("This may be out of date")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Refresh" })).toBeInTheDocument();
  });
});

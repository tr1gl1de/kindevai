// KIN-422: the question before an interrupt is fetched when the mode is chosen; when it does not come, the field stays.
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { expect, it, vi } from "vitest";
import { json, server } from "../../test/msw";
import { fill } from "../../test/render";
import { feedTask, renderFeed, talkOf } from "../../test/taskFeed";

const chunk = vi.hoisted(() => ({ asked: 0 }));
vi.mock("./InterruptConfirm", () => {
  chunk.asked++;
  throw new Error("Failed to fetch dynamically imported module");
});

it("keeps the field and its words when the confirmation cannot be loaded, and stops nothing", async () => {
  vi.spyOn(console, "error").mockImplementation(() => {});
  const posts: unknown[] = [];
  server.use(
    http.get("/api/approvals", () => json([])),
    http.get("/api/tasks/t1/talk", () => json(talkOf({ kind: "note", modes: [{ kind: "note", maxMessageChars: 1000 }, { kind: "interrupt", maxMessageChars: 1000, stops: [{ stepId: "s1", fence: 1, title: "API" }] }] }))),
    http.post("/api/tasks/t1/talk/messages", async ({ request }) => {
      posts.push(await request.json());
      return json({}, 202);
    }),
  );
  await renderFeed(feedTask({ canManage: true, task: { state: "RUNNING" } }));
  const box = await screen.findByRole("textbox", { name: "Message about the task" });
  const user = userEvent.setup();
  expect(chunk.asked).toBe(0);
  await user.click(screen.getByRole("radio", { name: "Interrupt" }));
  await waitFor(() => expect(chunk.asked).toBe(1));
  await fill(user, box, "Use the bills table");
  for (let i = 0; i < 2; i++) {
    await user.click(screen.getByRole("button", { name: "Interrupt" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Not sent: the confirmation could not be loaded.");
    expect(screen.getByRole("textbox", { name: "Message about the task" })).toBe(box);
    expect(box).toHaveValue("Use the bills table");
  }
  expect(posts).toEqual([]);
});

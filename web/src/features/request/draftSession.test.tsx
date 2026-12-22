// KIN-580: a session that ends by itself keeps what was typed for the same person, and for nobody else.
import "fake-indexeddb/auto";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type { Me } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { fill, renderApp } from "../../test/render";
import { kept } from "./forget";

const bob: Me = { id: "u2", login: "bob", role: "owner", mustChangePassword: false };

/** The task's chat as a screen; a question sent there finds the session ended. */
async function expire() {
  let current: Me | null = owner;
  server.use(
    http.get("/api/auth/me", () => (current ? json(current) : apiError(401, "unauthenticated"))),
    http.post("/api/auth/login", async ({ request }) => {
      current = ((await request.json()) as { login: string }).login === "bob" ? bob : owner;
      return json({ user: current });
    }),
    http.get("/api/tasks/t1", () => json({ task: { id: "t1", projectId: "p1", title: "Add billing", state: "CREATED", planRevision: 0 },
      revision: null, planning: null, execution: null, canManage: true, pullRequests: [], time: { agentMs: 0, agentStatus: "none", calendarMs: 0 } })),
    http.get("/api/tasks/t1/tracker-actions", () => json({ actions: [] })),
    http.get("/api/tasks/t1/chat", () => json({ messages: [], active: null, wait: null, canAsk: true, maxMessageChars: 4000 })),
    http.post("/api/tasks/t1/chat/messages", () => {
      current = null;
      return apiError(401, "unauthenticated");
    }),
  );
  await renderApp("/tasks/t1/chat");
  const user = userEvent.setup();
  await fill(user, await box(), "half a question");
  await user.click(screen.getByRole("button", { name: "Send" }));
  expect(await screen.findByRole("heading", { level: 1, name: "Sign in" })).toBeInTheDocument();
  await new Promise((r) => setTimeout(r, 100));
  kept.clear(); // as after a reload: only the device has it
  return user;
}
const box = () => screen.findByRole("textbox", { name: "Your question to the agent" });
const signIn = async (user: ReturnType<typeof userEvent.setup>, login: string) => {
  await fill(user, await screen.findByLabelText("Login"), login);
  await fill(user, screen.getByLabelText("Password"), "a long password 1");
  await user.click(screen.getByRole("button", { name: "Sign in" }));
};

describe("an expired session (KIN-580)", () => {
  it("gives the same person the words back at the next sign-in", async () => {
    const user = await expire();
    await signIn(user, "owner");
    await waitFor(async () => expect(await box()).toHaveValue("half a question"));
  });

  it("shows another person nothing, and takes the words off the device", async () => {
    const user = await expire();
    await signIn(user, "bob");
    expect(await box()).toHaveValue("");
    await waitFor(() => expect(localStorage.getItem("kindevai.drafts")).toBeNull());
    expect(screen.queryByRole("button", { name: "Discard draft" })).not.toBeInTheDocument();
  });
});

// KIN-581: the app without a network: said once, in both shells and over a dialog; what was read stays, and nothing that
// decides something is done later by itself.
import { onlineManager } from "@tanstack/react-query";
import { act, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { afterEach, describe, expect, it } from "vitest";
import { checkConnection } from "../api/connection";
import type { Project } from "../api/types";
import { json, owner, server } from "../test/msw";
import { renderApp } from "../test/render";
import { stubViewport } from "../test/viewport";

const project: Project = { id: "p1", slug: "web", name: "Web", myRole: "owner", createdAt: "2026-12-22T10:00:00Z" };
const press = (el: HTMLElement) => userEvent.setup({ pointerEventsCheck: 0 }).click(el);
const settle = () => act(async () => void (await checkConnection()));

function world() {
  const net = { up: true, name: "Web", signOuts: 0 };
  server.use(
    http.all("*", () => (net.up ? undefined : HttpResponse.error())), // the network is one for every request
    http.get("/api/health", () => json({ status: "ok", version: "t" })),
    http.get("/api/auth/session", () => json({ authenticated: true, user: owner })),
    http.get("/api/projects", () => json([{ ...project, name: net.name }])),
    http.post("/api/auth/logout", () => {
      net.signOuts++;
      return new Response(null, { status: 204 });
    }),
  );
  return net;
}

let restore = () => {};
afterEach(() => {
  restore();
  restore = () => {};
});
const notices = () => screen.queryAllByText(/^No network\. Showing what was loaded last$/);

describe.each(["classic", "hybrid"])("the app without a network, %s shell (KIN-581)", (shell) => {
  const open = async () => {
    if (shell === "hybrid") {
      sessionStorage.removeItem("kindevai.shell");
      restore = stubViewport(1440);
    }
    const app = await renderApp("/projects");
    await screen.findAllByText("Web");
    return app;
  };

  it("says so once instead of other notices, keeps what was read, and goes on by itself", async () => {
    const net = world();
    const { client } = await open();
    net.up = false;
    await act(() => client.invalidateQueries());
    await waitFor(() => expect(notices()).toHaveLength(1));
    expect(notices()[0]!.closest("output")).toBeInTheDocument();
    expect(screen.queryByText("This may be out of date")).not.toBeInTheDocument();
    expect(screen.getAllByText("Web").length).toBeGreaterThan(0);
    net.up = true;
    net.name = "Fresh";
    await settle();
    await waitFor(() => expect(notices()).toHaveLength(0));
    expect((await screen.findAllByText("Fresh")).length).toBeGreaterThan(0);
    expect(screen.queryByText("This may be out of date")).not.toBeInTheDocument();
  });

  it("stays put away for this time offline, and says so again the next", async () => {
    const net = world();
    const { client } = await open();
    net.up = false;
    await settle();
    await press(await screen.findByRole("button", { name: "Dismiss" }));
    await act(() => client.invalidateQueries());
    await settle();
    expect(notices()).toHaveLength(0);
    expect(screen.queryByText("This may be out of date")).not.toBeInTheDocument();
    net.up = true;
    await settle();
    net.up = false;
    await settle();
    await waitFor(() => expect(notices()).toHaveLength(1));
  });
});

it("does not sign out later by itself: it says that it needs the network", async () => {
  const net = world();
  await renderApp("/projects");
  await screen.findAllByText("Web");
  net.up = false;
  await press(screen.getByRole("button", { name: /owner/i }));
  await press(await screen.findByRole("button", { name: "Sign out" }));
  expect(await screen.findByText(/This needs the network/)).toBeInTheDocument();
  expect(screen.getAllByText("Web").length).toBeGreaterThan(0);
  net.up = true;
  await settle();
  await new Promise((r) => setTimeout(r, 50));
  expect(net.signOuts).toBe(0);
  expect(onlineManager.isOnline()).toBe(true);
});

// KIN-187: when a page's API fails, every routed page keeps its heading (and, on a detail page, its back link) and
// shows the shared ErrorState card with Try again — never a bare sentence where the page used to be.
import { screen, waitFor, within } from "@testing-library/react";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import { apiError, json, owner, server } from "../test/msw";
import { renderApp } from "../test/render";

interface Case {
  route: string;
  heading: string;
  back?: { name: string; href: string };
}

const lists: Case[] = [
  { route: "/", heading: "Overview" },
  { route: "/projects", heading: "Projects" },
  { route: "/tasks", heading: "Tasks" },
  { route: "/inbox", heading: "Waiting for you" },
  { route: "/approvals", heading: "Waiting for you" },
  { route: "/alerts", heading: "Waiting for you" },
  { route: "/machines", heading: "Machines" },
];

const details: Case[] = [
  { route: "/projects/p1", heading: "Project", back: { name: "Projects", href: "/projects" } },
  { route: "/tasks/t1", heading: "Task", back: { name: "Tasks", href: "/tasks" } },
  { route: "/tasks/t1/plan/revisions/2", heading: "Plan revision 2", back: { name: "Back to the task", href: "/tasks/t1" } },
  { route: "/approvals/a1", heading: "Approval", back: { name: "Decisions", href: "/approvals" } },
  { route: "/machines/r1", heading: "Machine", back: { name: "Machines", href: "/machines" } },
];

/** The signed-in Owner; every other read of the API answers 500. */
function failEverything() {
  server.use(
    http.get("/api/auth/session", () => json({ authenticated: true, user: owner })),
    http.get("/api/setup/status", () => json({ setupRequired: false })),
    http.get("/api/*", () => apiError(500, "internal")),
  );
}

async function expectPageError({ route, heading, back }: Case) {
  failEverything();
  await renderApp(route);
  const h1 = await screen.findByRole("heading", { level: 1, name: heading });
  const main = h1.closest("main")!;
  const backLink = back ? within(main).getByRole("link", { name: back.name }) : null;
  expect(backLink?.getAttribute("href") ?? null).toBe(back?.href ?? null);
  // The Overview has a second alert ("Some of it could not be loaded") that may come first.
  const card = await waitFor(() => {
    const found = within(main).getAllByRole("alert").map((a) => a.closest(".error-state")).find(Boolean);
    expect(found).toBeTruthy();
    return found!;
  });
  expect(card).toHaveTextContent("This could not be loaded");
  expect(within(card as HTMLElement).getByRole("button", { name: "Try again" })).toBeInTheDocument();
}

describe("page errors (KIN-187)", () => {
  it.each(lists)("list $route keeps its heading and shows the error card", expectPageError);
  it.each(details)("detail $route keeps its heading and back link and shows the error card", expectPageError);
});

describe("detail pages while they load (KIN-187)", () => {
  // The plan revision page draws its heading's place instead: its loaded heading is the same text.
  it.each(details.filter((d) => !d.route.includes("/revisions/")))("$route keeps its heading and back link before its data arrives", async ({ route, heading, back }) => {
    server.use(
      http.get("/api/auth/session", () => json({ authenticated: true, user: owner })),
      http.get("/api/setup/status", () => json({ setupRequired: false })),
      http.get("/api/*", () => new Promise<Response>(() => {})),
    );
    await renderApp(route);
    const h1 = await screen.findByRole("heading", { level: 1, name: heading });
    const main = h1.closest("main")!;
    expect(within(main).getByRole("link", { name: back!.name })).toHaveAttribute("href", back!.href);
    expect(main.querySelector('[aria-busy="true"]')).not.toBeNull();
  });
});

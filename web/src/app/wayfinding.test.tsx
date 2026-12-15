// KIN-375: "what is where": a section has one icon, the same in the menu, over its page, on its tab and in the links to it.
import { screen, within } from "@testing-library/react";
import { http } from "msw";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import "../features/dashboard/OverviewPage"; // loaded before the first test, whose wait would pay for it
import { sections } from "../features/settings/sections";
import { json, owner, server } from "../test/msw";
import { renderApp } from "../test/render";
import { stubViewport } from "../test/viewport";
import { boardIcon } from "../ui/icons";
import { placeIcon } from "./NavIcon";
import { navPath, type NavPage } from "./navigation";

let restore = () => {};
beforeEach(() => {
  restore = stubViewport(1440);
  server.use(http.get("/api/auth/me", () => json(owner)));
});
afterEach(() => restore());

const shape = (el: Element | null | undefined) => el?.querySelector("svg")?.innerHTML;
const heading = () => screen.findByRole("heading", { level: 1 });
const link = (nav: string, href: string) => screen.getByRole("navigation", { name: nav }).querySelector(`a[href="${href}"]`);

describe("wayfinding", () => {
  it.each((Object.keys(navPath) as NavPage[]).filter((p) => p !== "board"))("%s: the page has the icon of its menu item", async (page) => {
    await renderApp(navPath[page]);
    const title = await heading();
    expect(shape(title)).toBeTruthy();
    expect(shape(title)).toBe(shape(link("Main", navPath[page])));
    expect(title.querySelector("svg")).toHaveAttribute("aria-hidden", "true");
  });

  it.each(sections.map((s) => s.to))("%s: the page has the icon of its section of Settings", async (to) => {
    await renderApp(to);
    const title = await heading();
    expect(shape(title)).toBeTruthy();
    expect(shape(title)).toBe(shape(link("Settings", to)));
  });

  it("keeps the section's icon on a page inside it, also when it fails", async () => {
    server.use(http.get("/api/tasks/t1", () => json({ code: "internal" }, 500)));
    await renderApp("/tasks/t1");
    await screen.findByRole("alert");
    expect(shape(await heading())).toBe(shape(link("Main", "/tasks")));
  });

  // The Board item leads on to the board of a project.
  it.each(["/board", "/projects/p1/board", "/issues/PAY-1"])("%s: belongs to the board", (path) => {
    expect(placeIcon(path)).toBe(boardIcon);
  });

  it("gives the queue an icon of its own, the one on the link to it", async () => {
    const { unmount } = await renderApp("/inbox");
    const to = shape(await screen.findByRole("link", { name: "Agent queue" }));
    expect(to).toBeTruthy();
    unmount();
    await renderApp("/queues");
    expect(shape(await heading())).toBe(to);
  });

  it("marks each filter of Waiting for you with a shape of its own beside its name", async () => {
    await renderApp("/inbox");
    const tabs = within(await screen.findByRole("navigation", { name: "Show what waits" })).getAllByRole("link");
    expect(tabs.map((x) => x.firstElementChild?.tagName)).toEqual(tabs.map(() => "svg"));
    expect(new Set(tabs.map(shape)).size).toBe(4);
    expect(tabs.map((x) => x.textContent?.trim())).not.toContain("");
  });

  it("puts no icon over a screen that is not a section", async () => {
    await renderApp("/nowhere");
    expect(shape(await heading())).toBeUndefined();
  });
});

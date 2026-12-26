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
  // KIN-674: the menu has the section's icon; the page's title is words only.
  it.each((Object.keys(navPath) as NavPage[]).filter((p) => p !== "board"))("%s: the title has no icon, the menu item has", async (page) => {
    await renderApp(navPath[page]);
    expect(shape(await heading())).toBeUndefined();
    expect(shape(link("Main", navPath[page]))).toBeTruthy();
  });

  it.each(sections.map((s) => s.to))("%s: the title has no icon, the section of Settings has", async (to) => {
    await renderApp(to);
    expect(shape(await heading())).toBeUndefined();
    expect(shape(link("Settings", to))).toBeTruthy();
  });

  // The Board item leads on to the board of a project.
  it.each(["/board", "/projects/p1/board", "/issues/PAY-1"])("%s: belongs to the board", (path) => {
    expect(placeIcon(path)).toBe(boardIcon);
  });

  it("marks each filter of Waiting for you with a shape of its own beside its name", async () => {
    await renderApp("/inbox");
    const tabs = within(await screen.findByRole("navigation", { name: "Show what waits" })).getAllByRole("link");
    expect(tabs.map((x) => x.firstElementChild?.tagName)).toEqual(tabs.map(() => "svg"));
    expect(new Set(tabs.map(shape)).size).toBe(4);
    expect(tabs.map((x) => x.textContent?.trim())).not.toContain("");
  });
});

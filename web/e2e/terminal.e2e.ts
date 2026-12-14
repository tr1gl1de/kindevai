import { expect } from "@playwright/test";
import { DEMO_PASSWORD } from "./support/demo";
import type { Variant } from "./support/matrix";
import { ids, prepare, settle, test } from "./support/page";

// KIN-203: opening the runner terminal (the demo's simulated shell on build-01) logs no console error and trips no
// Content Security Policy rule — xterm.js styles itself at runtime and the CSP allows no inline styles — and the
// terminal looks as recorded. Its own project ("terminal", playwright.config.ts) runs it after every matrix project:
// opening a terminal raises a "Terminal opened" alert that would otherwise show on the other screens. KIN-205: truecolor
// output shows its colours under the same strict CSP.
test.describe("runner terminal", () => {
  test.use({ storageState: JSON.parse(process.env.VISUAL_STATE ?? "{}") });
  test("the terminal opens without console errors or CSP violations and looks right", async ({ page, errors }, info) => {
    await page.addInitScript(() => {
      const w = window as unknown as { kindevaiCsp: string[] };
      w.kindevaiCsp = [];
      document.addEventListener("securitypolicyviolation", (e) => w.kindevaiCsp.push(`${e.effectiveDirective} ${e.blockedURI}`));
    });
    await prepare(page, info.project.metadata as Variant, { name: "machine-access", path: (i) => `/machines/${i.runner}?tab=access` });
    await page.goto(`/machines/${ids().runner}?tab=access`);
    await settle(page);

    await page.getByRole("button", { name: "Open terminal" }).click();
    const dialog = page.getByRole("dialog").or(page.getByRole("alertdialog"));
    await dialog.getByLabel("Your password").fill(DEMO_PASSWORD);
    await dialog.getByRole("button", { name: "Confirm with password" }).click();
    const panel = page.locator(".terminal-panel");
    await expect(panel.getByText("Connected", { exact: true })).toBeVisible();
    await expect(panel.locator(".xterm-rows")).toContainText("kindevai@build-01:~$");
    await page.evaluate(() => document.fonts.ready.then(() => undefined));

    await expect.soft(panel).toHaveScreenshot("terminal.png");
    // KIN-205: 24-bit (truecolor) output, as modern CLIs print it. xterm's DOM renderer styles each such cell inline,
    // which the CSP refuses as a style attribute: the colours must still show (the demo shell's `colors` sample).
    await panel.locator(".xterm-helper-textarea").focus();
    await page.keyboard.type("colors");
    await page.keyboard.press("Enter");
    const rows = panel.locator(".xterm-rows");
    // KIN-283: in the terminal Ctrl+K is the shell's, not the command palette's.
    await page.keyboard.press("Control+k");
    await expect(page.locator("dialog[open]")).toHaveCount(0);
    const fg = rows.locator("span", { hasText: "foreground #ff7900" }).last();
    const bg = rows.locator("span", { hasText: "background #2e5bff" }).last();
    await expect(fg).toHaveCSS("color", "rgb(255, 121, 0)");
    await expect(bg).toHaveCSS("background-color", "rgb(46, 91, 255)");
    await expect(bg).toHaveCSS("color", "rgb(255, 255, 255)");
    // A resize after opening re-measures the cells and rewrites xterm's styles: still nothing for the CSP to refuse.
    const before = await panel.locator(".xterm-screen").boundingBox();
    await page.setViewportSize({ width: 900, height: 700 });
    await expect.poll(async () => (await panel.locator(".xterm-screen").boundingBox())?.width).not.toBe(before?.width);
    const csp = await page.evaluate(() => (window as unknown as { kindevaiCsp: string[] }).kindevaiCsp);
    expect.soft(csp, "CSP violations").toEqual([]);
    expect.soft(errors, "console errors").toEqual([]);
  });
});

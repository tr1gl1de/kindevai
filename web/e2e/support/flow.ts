import { expect, type BrowserContext, type Page } from "@playwright/test";
import { DEMO_LOGIN, DEMO_PASSWORD } from "./demo";

type Cookies = Awaited<ReturnType<BrowserContext["cookies"]>>;

/** The session of the first sign-in; the flow files run one after another in one worker process. */
let session: Cookies | undefined;

/**
 * Opens the app signed in as the demo Owner. Flow tests that are not about signing in share one session: the server
 * allows ten password sign-ins a minute, and the flows together reach that (KIN-246).
 */
export async function signIn(page: Page) {
  if (session) await page.context().addCookies(session);
  await page.goto("/?view=overview"); // KIN-657: a phone opens "/" with the chat
  const overview = page.getByRole("heading", { level: 1, name: "Overview" });
  const byPassword = page.getByRole("button", { name: "Use login and password" });
  await expect(overview.or(byPassword)).toBeVisible();
  if (await byPassword.isVisible()) {
    await byPassword.click();
    await page.getByLabel("Login").fill(DEMO_LOGIN);
    await page.getByLabel("Password").fill(DEMO_PASSWORD);
    await page.getByRole("button", { name: "Sign in", exact: true }).click();
    await expect(overview).toBeVisible();
    session = await page.context().cookies();
  }
}

/**
 * A notice by its text. Radix keeps a visually hidden copy of each one for screen readers beside the list (KIN-447), so
 * a page-wide getByText finds it twice (strict mode violation, KIN-464); this stays inside the list on screen.
 */
export function notice(page: Page, text: string | RegExp) {
  return page.locator("ol.notices").getByText(text);
}

import { extname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { expect, test as base, type Page, type Route } from "@playwright/test";
import { isClosingError } from "./closing";
import { DEMO_NOW, pinLiveValues, type Ids } from "./demo";
import { telegramTheme, type Variant } from "./matrix";
import { PlannedRefusal } from "./refusals";
import type { Screen } from "./screens";
import { holdableMedia } from "./overviewLayout";

// The visual suite's page fixtures (KIN-155), shared by visual.e2e.ts and terminal.e2e.ts.

const LOCALE_KEY = "kindevai.locale"; // src/i18n LOCALE_STORAGE_KEY

// Console errors of the page under test (a fixture, so the listener is attached before the first navigation).
export const test = base.extend<{ errors: string[] }>({
  errors: async ({ page }, provide) => {
    const errors: string[] = [];
    page.on("console", (m) => {
      // Failed requests are judged by the response listener below (Chromium logs them without the URL).
      if (m.type() === "error" && !/^Failed to load resource:/.test(m.text())) errors.push(m.text().slice(0, 300));
    });
    page.on("response", (r) => {
      // No failure is expected: the signed-out session probe answers 200 (KIN-203). Only the screen's planned refusal,
      // served once by prepare's route handler, is excused (KIN-456).
      if (r.status() < 400) return;
      const path = new URL(r.url()).pathname;
      if (refusals.get(page)?.excuses(r.request().method(), r.status(), path)) return;
      errors.push(`HTTP ${r.status()} ${path}`);
    });
    page.on("pageerror", (e) => errors.push(`uncaught: ${e.message}`));
    await provide(errors);
  },
});

/** The planned refusal of the screen each page shows (set by prepare). */
const refusals = new WeakMap<Page, PlannedRefusal>();

export function ids(): Ids {
  return JSON.parse(process.env.VISUAL_IDS ?? "null") as Ids;
}

export function miniAppFragment(v: Variant): string {
  const user = JSON.stringify({ id: 1001, first_name: "Demo", language_code: v.lang });
  const initData = new URLSearchParams({ user, auth_date: "1764579600", hash: "0".repeat(64) }).toString();
  return (
    "#" +
    new URLSearchParams({
      tgWebAppData: initData,
      tgWebAppVersion: "8.0",
      tgWebAppPlatform: "ios",
      tgWebAppThemeParams: JSON.stringify(telegramTheme[v.theme]),
    }).toString()
  );
}

export async function prepare(page: Page, v: Variant, s: Screen, delayMs = 0) {
  await page.clock.setFixedTime(new Date(DEMO_NOW));
  await page.addInitScript(holdableMedia);
  if (s.gallery) await serveGallery(page);
  await page.addInitScript(([key, lang]) => window.localStorage.setItem(key!, lang!), [LOCALE_KEY, v.lang]);
  const refusal = new PlannedRefusal(s);
  refusals.set(page, refusal);
  // KIN-456: the same WebAuthn API in every browser the suite runs, so a passkey button never depends on it. Nothing is
  // ever asked of it: a screenshot does not press the button.
  if (s.webauthn) {
    await page.addInitScript(() => {
      const never = () => new Promise<never>(() => {});
      Object.defineProperty(window, "PublicKeyCredential", { value: function PublicKeyCredential() {}, configurable: true });
      Object.defineProperty(navigator, "credentials", { value: { get: never, create: never }, configurable: true });
    });
  }
  // Every API call goes through route.fetch() (no streaming endpoints exist; an SSE/WebSocket one would need a bypass).
  await page.route("**/api/**", (route) => answerApi(page, route, s, refusal, delayMs).catch(ignoreClosing));
}

/** Throws again what is not a page or context closing under a busy handler (KIN-412): the test has ended, nothing to answer. */
function ignoreClosing(e: unknown) {
  if (!isClosingError(e)) throw e;
}

async function answerApi(page: Page, route: Route, s: Screen, refusal: PlannedRefusal, delayMs: number) {
  // Setup status is rate-limited per client address (1/s), and every page load asks: the suite answers it with the
  // server's own answer from global-setup (or "setup required" for the wizard screen).
  const path = new URL(route.request().url()).pathname;
  if (path === "/api/setup/status") {
    return route.fulfill({ json: s.setupRequired ? { setupRequired: true } : JSON.parse(process.env.VISUAL_SETUP ?? "null") });
  }
  if (s.fail?.test(path)) {
    return route.fulfill({ status: 500, json: { error: "internal", message: "internal" } });
  }
  // The event stream of something the screen answers itself: open, with nothing to say.
  if (s.answers && path.endsWith("/events") && path.slice(0, -"/events".length) in s.answers) {
    return route.fulfill({ contentType: "text/event-stream", body: "retry: 600000\n\n" });
  }
  const answer = route.request().method() === "GET" ? s.answers?.[path] : undefined;
  if (answer !== undefined) return route.fulfill({ json: answer });
  if (s.write && s.write.path === path && s.write.method === route.request().method()) {
    refusal.served(s.write.method, s.write.status, path);
    return route.fulfill({ status: s.write.status, json: s.write.json });
  }
  if (s.answer?.path.test(path)) return route.fulfill({ json: await s.answer.json(async (p) => (await page.request.get(p)).json(), path) });
  if (delayMs) await new Promise((r) => setTimeout(r, delayMs));
  const res = await route.fetch();
  if (!(res.headers()["content-type"] ?? "").includes("json")) return route.fulfill({ response: res });
  return route.fulfill({ response: res, body: pinLiveValues(await res.text()) });
}

const TYPES: Record<string, string> = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".woff2": "font/woff2", ".svg": "image/svg+xml" };

/** KIN-333: the development gallery, built by `make visual-build`, under the server's own security headers (CSP). */
async function serveGallery(page: Page) {
  const root = fileURLToPath(new URL("../../build/gallery/", import.meta.url));
  await page.route("**/gallery/**", (route) => serveGalleryFile(page, route, root).catch(ignoreClosing));
}

async function serveGalleryFile(page: Page, route: Route, root: string) {
  const csp = (await page.request.get("/")).headers()["content-security-policy"];
  if (!csp) throw new Error("the server sends no Content-Security-Policy");
  const file = new URL(route.request().url()).pathname.slice("/gallery/".length);
  await route.fulfill({ path: join(root, file), contentType: TYPES[extname(file)], headers: { "content-security-policy": csp } });
}

/** `except`: a region whose aria-busy is the thing under test (a running agent's streaming message), not a loading state. */
export async function settle(page: Page, except?: string) {
  await expect(page.getByRole("heading", { level: 1 }).first()).toBeVisible();
  await expect(page.locator('[aria-busy="true"]:not(.gallery *)' + (except ? `:not(${except}, ${except} *)` : ""))).toHaveCount(0);
  await page.waitForLoadState("networkidle");
  await page.evaluate(() => document.fonts.ready.then(() => undefined));
}

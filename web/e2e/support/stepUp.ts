import type { APIRequestContext, APIResponse, Page } from "@playwright/test";

/**
 * Sends a request in the signed-in session; a 403 step_up_required (KIN-441: tokens, secrets, accounts, member roles,
 * L2/L3 approvals) is confirmed with the password and the request is retried once, as the panel does.
 */
export async function fetchConfirmed(request: APIRequestContext, url: string, at: string, init: { method: string; data?: unknown },
  password: string): Promise<APIResponse> {
  const send = () => request.fetch(url + at, { method: init.method, data: init.data, headers: { Origin: url } });
  const res = await send();
  if (res.status() !== 403) return res;
  const body = (await res.json().catch(() => ({}))) as { error?: string; scope?: string };
  if (body.error !== "step_up_required" || !body.scope) return res;
  await request.fetch(url + "/api/auth/step-up", { method: "POST", data: { method: "password", scope: body.scope, password },
    headers: { Origin: url } });
  return send();
}

/**
 * KIN-442: answers the panel's step-up prompt with the password each time it opens in front of a flow (adding a runner,
 * approving it, an L2/L3 approval, repositories, members, integration secrets). It watches the page by itself, so a flow
 * that then waits on the API (expect.poll) sees the change too; the prompt is modal, so the flow's next click waits until
 * it has closed. Each prompt is a new element: the next one is answered once the previous one has gone.
 */
export async function confirmStepUps(page: Page, password: string) {
  const dialog = page.getByRole("alertdialog", { name: /Confirm it’s you|Подтвердите, что это вы/ });
  const answer = async () => {
    while (!page.isClosed()) {
      try {
        await dialog.waitFor({ state: "visible", timeout: 0 });
        const prompt = await dialog.elementHandle({ timeout: 5_000 });
        await dialog.getByLabel(/^(Your password|Ваш пароль)$/).fill(password, { timeout: 10_000 });
        await dialog.getByRole("button", { name: /^(Confirm with password|Подтвердить паролем)$/ }).click({ timeout: 10_000 });
        await prompt?.waitForElementState("hidden", { timeout: 30_000 });
      } catch {
        // the page closed, or the prompt went away by itself: look again while the page lives
      }
    }
  };
  void answer(); // ends with the page; a prompt left open fails the flow's own next step
}

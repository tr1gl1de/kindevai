import { expect, type APIRequestContext, type APIResponse, type Page } from "@playwright/test";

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
 * approving it, an L2/L3 approval, a repository, members, integration secrets). It follows the panel's own requests: each
 * 403 step_up_required the page receives is answered in its prompt, so a flow that then waits on the API (expect.poll)
 * sees the change too. The prompt is modal, so the flow's next click waits until it has closed.
 */
export async function confirmStepUps(page: Page, password: string) {
  const dialog = page.getByRole("alertdialog", { name: /Confirm it’s you|Подтвердите, что это вы/ });
  let queue = Promise.resolve();
  page.on("response", (res) => {
    if (res.status() !== 403 || new URL(res.url()).pathname.startsWith("/api/auth/step-up")) return;
    queue = queue.then(async () => {
      const body = (await res.json().catch(() => ({}))) as { error?: string; methods?: unknown[] };
      if (body.error !== "step_up_required" || !body.methods?.length) return;
      await dialog.getByLabel(/^(Your password|Ваш пароль)$/).fill(password);
      await dialog.getByRole("button", { name: /^(Confirm with password|Подтвердить паролем)$/ }).click();
      await expect(dialog).toBeHidden();
    }).catch(() => {}); // the page closed meanwhile; a prompt left open fails the flow's own next step
  });
}

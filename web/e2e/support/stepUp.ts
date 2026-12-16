import type { APIRequestContext, APIResponse } from "@playwright/test";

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

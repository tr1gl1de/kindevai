import { answered, checkConnection, gatewayStatus, isOffline } from "./connection";
import type { ApiErrorBody, Health, StepUpMethod } from "./types";

/** A failed API call. status 0 means the server could not be reached. */
export class ApiError extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
    readonly field?: string,
    /** Machine detail from the body's message (e.g. a validation code). */
    readonly detail?: string,
    /** The whole error body, for errors that carry more than a code (e.g. a limit's retryAfterSec). */
    readonly body?: Record<string, unknown>,
  ) {
    super(`${status} ${code}`);
    this.name = "ApiError";
  }
}

export function isApiError(e: unknown, code?: string): e is ApiError {
  return e instanceof ApiError && (code === undefined || e.code === code);
}

/**
 * What a 403 step_up_required asks for (KIN-441): the scope to confirm, its tier, its reuse family (KIN-440: one sensitive
 * grant covers the family) and the methods the account has; without methods the prompt asks the server for them.
 */
export interface StepUpChallenge {
  scope: string;
  tier: string;
  family: string;
  methods?: StepUpMethod[];
}

/** Shows the step-up prompt and resolves true once the scope is granted, false when the user cancels. */
export type StepUpHandler = (challenge: StepUpChallenge, signal?: AbortSignal) => Promise<boolean>;

let stepUpHandler: StepUpHandler | null = null;

/**
 * KIN-442: the one place a 403 step_up_required is answered. The shell registers the prompt here; every request then
 * gets it, and the original request is sent again once after the grant. Returns the unregister function.
 */
export function setStepUpHandler(handler: StepUpHandler): () => void {
  stepUpHandler = handler;
  return () => {
    if (stepUpHandler === handler) stepUpHandler = null;
  };
}

/** The user closed the step-up prompt: nothing was changed, and the shell has already said so. */
export function isStepUpCancelled(e: unknown): e is ApiError {
  return isApiError(e, "step_up_cancelled");
}

/** The step-up endpoints answer step_up_required themselves (an expired passkey challenge): never a prompt for those. */
const isStepUpEndpoint = (path: string) => path.startsWith("/api/auth/step-up");

/**
 * JSON request to the Control Plane (same origin, session cookie). A 403 step_up_required opens the step-up prompt
 * (KIN-442); after a grant the request is sent once more, and only once: a second refusal is returned as it is, so a
 * request that changes something never goes out a third time.
 */
export async function api<T>(method: string, path: string, body?: unknown, signal?: AbortSignal): Promise<T> {
  try {
    return await send<T>(method, path, body, signal);
  } catch (e) {
    const handler = stepUpHandler;
    if (!handler || !isApiError(e, "step_up_required") || isStepUpEndpoint(path) || signal?.aborted) throw e;
    const scope = typeof e.body?.scope === "string" ? e.body.scope : "";
    const challenge: StepUpChallenge = {
      scope,
      tier: typeof e.body?.tier === "string" ? e.body.tier : "dangerous",
      family: typeof e.body?.family === "string" && e.body.family ? e.body.family : scope.split(":", 1)[0]!,
      methods: Array.isArray(e.body?.methods) ? (e.body.methods as StepUpMethod[]) : undefined,
    };
    // No way to confirm (a password-less account without Telegram): the caller explains, a prompt could not help.
    if (!scope || challenge.methods?.length === 0) throw e;
    const granted = await handler(challenge, signal);
    signal?.throwIfAborted();
    if (!granted) throw new ApiError(403, "step_up_cancelled", undefined, undefined, { scope: challenge.scope });
    return send<T>(method, path, body, signal);
  }
}

async function send<T>(method: string, path: string, body: unknown, signal: AbortSignal | undefined): Promise<T> {
  let res: Response;
  let text: string;
  try {
    res = await fetch(path, {
      method,
      signal,
      credentials: "same-origin",
      headers: body === undefined ? { Accept: "application/json" } : { Accept: "application/json", "Content-Type": "application/json" },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
    text = await res.text();
  } catch (e) {
    return unanswered(signal, e);
  }
  let data: unknown;
  let json = true;
  try {
    data = text ? JSON.parse(text) : undefined;
  } catch {
    json = false;
  }
  // Somebody else's page instead of the answer (the sign-in of a Wi-Fi): the server did not hear of it.
  if (res.ok && !json) return unanswered(signal);
  answered(json && !(gatewayStatus(res.status) && data === undefined));
  if (!res.ok) {
    const err = data as Partial<ApiErrorBody> | undefined;
    let extra = data !== null && typeof data === "object" ? (data as Record<string, unknown>) : undefined;
    // A limit that names its wait only in Retry-After (seconds) gets it as retryAfterSec, like the ones in the body.
    const retryAfter = Number(res.headers.get("Retry-After") ?? "");
    if (retryAfter > 0 && extra?.retryAfterSec === undefined) extra = { ...extra, retryAfterSec: retryAfter };
    throw new ApiError(res.status, err?.error ?? "unknown", err?.field, err?.message, extra);
  }
  return data as T;
}

/** KIN-581: whether it is this request or the network is found out first, so that it is said right. */
export async function unanswered(signal?: AbortSignal, cause?: unknown): Promise<never> {
  if (signal?.aborted && cause) throw cause;
  if (!isOffline()) await checkConnection();
  if (signal?.aborted && cause) throw cause;
  throw new ApiError(0, "network");
}

export function fetchHealth(signal?: AbortSignal): Promise<Health> {
  return api<Health>("GET", "/api/health", undefined, signal);
}

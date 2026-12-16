import { api } from "../../api/client";
import type { StepUpMethod, StepUpView } from "../../api/types";

export type { StepUpMethod, StepUpView };

export function fetchStepUpMethods(signal?: AbortSignal) {
  return api<{ methods: StepUpMethod[] }>("GET", "/api/auth/step-up", undefined, signal);
}

export function confirmWithPassword(scope: string, password: string) {
  return api<StepUpView>("POST", "/api/auth/step-up", { method: "password", scope, password });
}

export function startTelegramStepUp(scope: string, lang: string) {
  return api<StepUpView>("POST", "/api/auth/step-up", { method: "telegram", scope, lang });
}

export function fetchStepUp(id: string, signal?: AbortSignal) {
  return api<StepUpView>("GET", `/api/auth/step-up/${encodeURIComponent(id)}`, undefined, signal);
}

/** Passkey step-up (KIN-152), first call: a challenge with WebAuthn request options. */
export function startPasskeyStepUp(scope: string) {
  return api<StepUpView>("POST", "/api/auth/step-up", { method: "passkey", scope });
}

/** Passkey step-up, second call: the assertion for the challenge; answers granted. */
export function finishPasskeyStepUp(scope: string, challengeId: string, credential: unknown) {
  return api<StepUpView>("POST", "/api/auth/step-up", { method: "passkey", scope, challengeId, credential });
}

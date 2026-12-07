import { useEffect, useRef, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import type { TFunction } from "i18next";
import { api, isApiError } from "../../api/client";
import type { LoginResult, PasskeyLoginBegin } from "../../api/types";
import { Button } from "../../ui/Button";
import { errorMessage } from "../../ui/errors";
import { keys } from "./api";
import { conditionalMediationAvailable, isPasskeyCancel } from "./passkey";
import { getAssertion } from "./webauthn";

// KIN-150: passwordless sign-in on the login page — the "Sign in with a passkey" button and the login field's
// autofill (conditional mediation). Loaded lazily by LoginPage only where the server offers passkeys.

/** A sign-in challenge lives 2 minutes; the waiting autofill request is renewed before it expires. */
const CONDITIONAL_RENEW_MS = 100_000;
/** Autofill requests per page view (about 50 minutes of renewals): an idle login page stops spending sign-in attempts. */
const MAX_AUTOFILL_ROUNDS = 30;

function passkeyError(t: TFunction, err: unknown): string {
  if (isApiError(err, "passkey_invalid")) return t("login.passkeyInvalid");
  if (isApiError(err, "passkeys_unavailable")) return t("login.passkeyUnavailable");
  return errorMessage(t, err);
}

function PasskeyIcon() {
  return (
    <svg viewBox="0 0 24 24" width="20" height="20" aria-hidden="true" focusable="false">
      <circle cx="9" cy="8" r="4" fill="none" stroke="currentColor" strokeWidth="2" />
      <path d="M2 20c0-3.3 3.1-6 7-6 1.3 0 2.5.3 3.5.8" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" />
      <circle cx="18" cy="14" r="2.5" fill="none" stroke="currentColor" strokeWidth="2" />
      <path d="M18 16.5V22m0-2.5h2" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" />
    </svg>
  );
}

/**
 * Passwordless sign-in with a passkey (KIN-150): begin → navigator.credentials.get() → finish. mediation
 * "conditional" waits for the user to pick a passkey from the login field's autofill; otherwise the browser shows its
 * passkey dialog. A closed dialog rejects with a NotAllowedError DOMException.
 */
export function usePasskeyLogin() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async ({ mediation, signal }: { mediation?: "conditional"; signal?: AbortSignal }) => {
      const begin = await api<PasskeyLoginBegin>("POST", "/api/auth/passkeys/login/begin", {}, signal);
      const credential = await getAssertion(begin.options, signal, mediation);
      return api<LoginResult>("POST", "/api/auth/passkeys/login/finish", { challengeId: begin.challengeId, credential });
    },
    onSuccess: (res) => {
      qc.removeQueries({ predicate: (q) => q.queryKey[0] !== keys.me[0] && q.queryKey[0] !== keys.setup[0] });
      qc.setQueryData(keys.me, res.user);
    },
  });
}

/** The passkey part of the login page; errors go to the page's alert through onError. */
export function PasskeySignIn({ onError }: { onError: (message: string | undefined) => void }) {
  const { t } = useTranslation();
  const passkey = usePasskeyLogin(); // the "Sign in with a passkey" button
  // Conditional mediation: passkeys offered in the login field's autofill. mutateAsync is stable across renders.
  const { mutateAsync: autofillLogin } = usePasskeyLogin();
  const conditional = useRef<AbortController | null>(null);
  const [autofillRound, setAutofillRound] = useState(0);

  // Conditional UI: one waiting request at a time, renewed before its challenge expires and after a refused passkey.
  // Any other failure (rate limit, unavailable, network, a browser refusing conditional requests) stops it for this
  // page view: renewing at once would loop, and every begin counts against the sign-in limit shared with passwords.
  useEffect(() => {
    if (autofillRound >= MAX_AUTOFILL_ROUNDS) return;
    let stopped = false;
    const ctl = new AbortController();
    let renew: ReturnType<typeof setTimeout> | undefined;
    void conditionalMediationAvailable().then((ok) => {
      if (!ok || stopped) return;
      conditional.current = ctl;
      renew = setTimeout(() => {
        ctl.abort();
        setAutofillRound((n) => n + 1);
      }, CONDITIONAL_RENEW_MS);
      autofillLogin({ mediation: "conditional", signal: ctl.signal }).then(
        () => undefined,
        (err: unknown) => {
          if (stopped || ctl.signal.aborted) return;
          clearTimeout(renew);
          if (!isPasskeyCancel(err)) onError(passkeyError(t, err));
          if (isApiError(err, "passkey_invalid")) setAutofillRound((n) => n + 1);
        },
      );
    });
    return () => {
      stopped = true;
      clearTimeout(renew);
      ctl.abort();
      if (conditional.current === ctl) conditional.current = null;
    };
  }, [autofillRound, autofillLogin, onError, t]);

  async function onPasskey() {
    onError(undefined);
    conditional.current?.abort(); // the browser allows one WebAuthn request at a time
    try {
      await passkey.mutateAsync({});
    } catch (err) {
      if (!isPasskeyCancel(err)) onError(passkeyError(t, err));
    } finally {
      setAutofillRound((n) => n + 1);
    }
  }

  return (
    <>
      <p className="login-divider">{t("login.or")}</p>
      <Button
        className="passkey-login"
        icon={<PasskeyIcon />}
        onClick={() => void onPasskey()}
        loading={passkey.isPending}
        loadingText={t("form.submitting")}
      >
        {t("login.passkey")}
      </Button>
    </>
  );
}

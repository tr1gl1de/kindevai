import { useCallback, useEffect, useRef, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { api, isApiError } from "../../api/client";
import type { LoginResult, PasskeyLoginBegin } from "../../api/types";
import { Button } from "../../ui/Button";
import { signInError } from "./signInError";
import { keys } from "./api";
import { PasskeyIcon } from "./PasskeyIcon";
import { conditionalMediationAvailable, isPasskeyCancel } from "./passkey";
import { getAssertion } from "./webauthn";

// KIN-150: passwordless sign-in on the login page — the "Sign in with a passkey" button (the page's primary since
// KIN-151) and the login field's autofill (conditional mediation). Loaded lazily by LoginPage only where the server offers passkeys.

/** A sign-in challenge lives 2 minutes; the waiting autofill request is renewed before it expires. */
const CONDITIONAL_RENEW_MS = 100_000;
/** Autofill requests per page view (about 50 minutes of renewals): an idle login page stops spending sign-in attempts. */
const MAX_AUTOFILL_ROUNDS = 30;

/**
 * Passwordless sign-in with a passkey (KIN-150): begin → navigator.credentials.get() → finish. mediation
 * "conditional" waits for the user to pick a passkey from the login field's autofill; otherwise the browser shows its
 * passkey dialog. A closed dialog rejects with a NotAllowedError DOMException.
 */
export function usePasskeyLogin() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async ({
      mediation,
      signal,
    }: {
      mediation?: "conditional";
      signal?: AbortSignal;
    }) => {
      const begin = await api<PasskeyLoginBegin>(
        "POST",
        "/api/auth/passkeys/login/begin",
        {},
        signal,
      );
      const credential = await getAssertion(begin.options, signal, mediation);
      return api<LoginResult>("POST", "/api/auth/passkeys/login/finish", {
        challengeId: begin.challengeId,
        credential,
      });
    },
    onSuccess: (res) => {
      qc.removeQueries({
        predicate: (q) =>
          q.queryKey[0] !== keys.me[0] && q.queryKey[0] !== keys.setup[0],
      });
      qc.setQueryData(keys.me, res.user);
    },
  });
}

/** The passkey part of the login page; errors go to the page's alert through onError. */
export function PasskeySignIn({
  onError,
}: {
  onError: (message: string | undefined) => void;
}) {
  const { t, i18n } = useTranslation();
  const passkeyError = useCallback(
    (err: unknown) => signInError(t, err, i18n.language),
    [t, i18n.language],
  );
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
          if (!isPasskeyCancel(err)) onError(passkeyError(err));
          if (isApiError(err, "passkey_invalid"))
            setAutofillRound((n) => n + 1);
        },
      );
    });
    return () => {
      stopped = true;
      clearTimeout(renew);
      ctl.abort();
      if (conditional.current === ctl) conditional.current = null;
    };
  }, [autofillRound, autofillLogin, onError, passkeyError]);

  async function onPasskey() {
    onError(undefined);
    conditional.current?.abort(); // the browser allows one WebAuthn request at a time
    try {
      await passkey.mutateAsync({});
    } catch (err) {
      if (!isPasskeyCancel(err)) onError(passkeyError(err));
    } finally {
      setAutofillRound((n) => n + 1);
    }
  }

  return (
    <Button
      variant="primary"
      className="passkey-login"
      icon={<PasskeyIcon />}
      onClick={() => void onPasskey()}
      loading={passkey.isPending}
      loadingText={t("form.submitting")}
    >
      {t("login.passkey")}
    </Button>
  );
}

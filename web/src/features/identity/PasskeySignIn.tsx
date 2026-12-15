import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { api } from "../../api/client";
import type { LoginResult, PasskeyLoginBegin } from "../../api/types";
import { Button } from "../../ui/Button";
import { signInError } from "./signInError";
import { keys } from "./api";
import { PasskeyIcon } from "./PasskeyIcon";
import { isPasskeyCancel } from "./passkey";
import { getAssertion } from "./webauthn";

/**
 * Passwordless sign-in with a passkey (KIN-150): begin → navigator.credentials.get() → finish, only when the person
 * presses the button (KIN-383). Passkeys among the login field's suggestions need autocomplete "username webauthn", and
 * with it Chrome no longer fills the saved password; the waiting request also spent sign-in attempts and showed errors
 * nobody had asked for (KIN-354). A closed dialog rejects with a NotAllowedError DOMException.
 */
export function usePasskeyLogin() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async () => {
      const begin = await api<PasskeyLoginBegin>("POST", "/api/auth/passkeys/login/begin", {});
      const credential = await getAssertion(begin.options);
      return api<LoginResult>("POST", "/api/auth/passkeys/login/finish", { challengeId: begin.challengeId, credential });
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
  const passkey = usePasskeyLogin();

  async function onPasskey() {
    onError(undefined);
    try {
      await passkey.mutateAsync();
    } catch (err) {
      if (!isPasskeyCancel(err)) onError(signInError(t, err, i18n.language));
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

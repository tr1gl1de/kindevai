import { useEffect, useRef, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import type { TFunction } from "i18next";
import { isApiError } from "../../api/client";
import { TextField } from "../../ui/Field";
import { FormAlert, PageHeading } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { useFieldErrors } from "../../ui/form";
import { Button } from "../../ui/Button";
import { useLogin, usePasskeyLogin } from "./api";
import { conditionalMediationAvailable, isPasskeyCancel } from "./passkey";
import { webauthnSupported } from "./webauthn";
import { useAuthMethods } from "../telegram/api";
import { TelegramLoginButton } from "../telegram/TelegramLoginButton";
import { AuthLayout } from "./AuthLayout";

const fields = ["login", "password"] as const;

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

export function LoginPage() {
  const { t } = useTranslation();
  const login = useLogin();
  const methods = useAuthMethods();
  const telegramUrl = methods.data?.telegram?.authUrl;
  const passkeyEnabled = !!methods.data?.passkey && webauthnSupported();
  const passkey = usePasskeyLogin(); // the "Sign in with a passkey" button
  // Conditional mediation: passkeys offered in the login field's autofill. mutateAsync is stable across renders.
  const { mutateAsync: autofillLogin } = usePasskeyLogin();
  const conditional = useRef<AbortController | null>(null);
  const [autofillRound, setAutofillRound] = useState(0);
  const { errors, show, clear, register } = useFieldErrors(fields);
  const [values, setValues] = useState({ login: "", password: "" });
  const [formError, setFormError] = useState<string>();

  // Conditional UI: one waiting request at a time, renewed before its challenge expires and after a refused passkey.
  // Any other failure (rate limit, unavailable, network, a browser refusing conditional requests) stops it for this
  // page view: renewing at once would loop, and every begin counts against the sign-in limit shared with passwords.
  useEffect(() => {
    if (!passkeyEnabled || autofillRound >= MAX_AUTOFILL_ROUNDS) return;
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
          if (!isPasskeyCancel(err)) setFormError(passkeyError(t, err));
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
  }, [passkeyEnabled, autofillRound, autofillLogin, t]);

  async function onPasskey() {
    setFormError(undefined);
    conditional.current?.abort(); // the browser allows one WebAuthn request at a time
    try {
      await passkey.mutateAsync({});
    } catch (err) {
      if (!isPasskeyCancel(err)) setFormError(passkeyError(t, err));
    } finally {
      setAutofillRound((n) => n + 1);
    }
  }

  async function onSubmit(ev: FormEvent) {
    ev.preventDefault();
    setFormError(undefined);
    const missing = Object.fromEntries(fields.filter((f) => !values[f].trim()).map((f) => [f, t("form.required")]));
    if (Object.keys(missing).length) {
      show(missing);
      return;
    }
    try {
      await login.mutateAsync({ login: values.login.trim(), password: values.password });
    } catch (err) {
      // One message for every credential problem: the server never says which part was wrong.
      setFormError(isApiError(err, "invalid_credentials") ? t("login.invalid") : errorMessage(t, err));
    }
  }

  return (
    <AuthLayout>
      <PageHeading>{t("login.title")}</PageHeading>
      <FormAlert message={formError} />
      <form noValidate onSubmit={onSubmit} aria-label={t("login.title")}>
        <TextField
          ref={register("login")}
          label={t("login.login")}
          error={errors.login}
          autoComplete={passkeyEnabled ? "username webauthn" : "username"}
          autoCapitalize="none"
          spellCheck={false}
          value={values.login}
          onChange={(e) => {
            setValues((v) => ({ ...v, login: e.target.value }));
            clear("login");
          }}
        />
        <TextField
          ref={register("password")}
          label={t("login.password")}
          error={errors.password}
          type="password"
          autoComplete="current-password"
          value={values.password}
          onChange={(e) => {
            setValues((v) => ({ ...v, password: e.target.value }));
            clear("password");
          }}
        />
        <button type="submit" className="button primary" disabled={login.isPending}>
          {login.isPending ? t("form.submitting") : t("login.submit")}
        </button>
      </form>
      {passkeyEnabled && (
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
      )}
      {telegramUrl && <TelegramLoginButton authUrl={telegramUrl} intent="login" divider={!passkeyEnabled} />}
    </AuthLayout>
  );
}

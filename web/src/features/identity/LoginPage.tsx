import { lazy, Suspense, useEffect, useId, useRef, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../api/client";
import { Button } from "../../ui/Button";
import { PasswordField, TextField } from "../../ui/Field";
import { FormAlert } from "../../ui/feedback";
import { useFieldErrors } from "../../ui/form";
import { useLogin } from "./api";
import { signInError } from "./signInError";
import { webauthnSupported } from "./webauthn";
import { useAuthMethods } from "../telegram/queries";
import { useInMiniApp } from "../telegram/TelegramContext";
import { openLink } from "../telegram/webapp";
import { TelegramLoginButton } from "../telegram/TelegramLoginButton";
import { AuthLayout } from "./AuthLayout";

const fields = ["login", "password"] as const;

// KIN-150: the passkey button loads on demand, so the initial bundle stays within its budget.
const PasskeySignIn = lazy(() => import("./PasskeySignIn").then((m) => ({ default: m.PasskeySignIn })));

/**
 * The sign-in page in the Kindevai brand (KIN-151): a passkey first (Honey primary), then Telegram, then login and
 * password, collapsed while another way exists. GET /api/auth/methods decides what is offered; unavailable ways
 * are hidden, not disabled. In the Telegram Mini App the automatic initData sign-in is used instead (App); its password
 * fallback offers no passkey (KIN-456: the Telegram webviews refuse every passkey ceremony for our RP ID).
 */
export function LoginPage() {
  const { t, i18n } = useTranslation();
  const login = useLogin();
  const methods = useAuthMethods();
  const telegramUrl = methods.data?.telegram?.authUrl;
  const miniApp = useInMiniApp();
  const passkeyEnabled = !!methods.data?.passkey && !miniApp && webauthnSupported();
  // An unreachable methods endpoint still leaves the password form: never lock the page.
  const passwordEnabled = methods.data?.password !== false;
  // KIN-456: in the Mini App a passkey needs the browser; when nothing else is offered, opening it is the way in.
  const passkeyInBrowser = miniApp && !!methods.data?.passkey;
  const others = passkeyEnabled || !!telegramUrl;
  const [expanded, setExpanded] = useState(false);
  const passwordOpen = passwordEnabled && (!others || expanded);
  const { errors, show, clear, register } = useFieldErrors(fields);
  const [formError, setFormError] = useState<string>();
  const formId = useId();
  const loginRef = useRef<HTMLInputElement | null>(null);
  const loginField = register("login");

  // Opening the collapsed form moves focus to its first field.
  useEffect(() => {
    if (expanded) loginRef.current?.focus();
  }, [expanded]);

  async function onSubmit(ev: FormEvent<HTMLFormElement>) {
    ev.preventDefault();
    setFormError(undefined);
    // From the fields themselves, which React does not control (KIN-383): a password manager may fill them without an
    // event, and a controlled field would lose that text at the next render.
    const form = new FormData(ev.currentTarget);
    const sent = { login: String(form.get("username")), password: String(form.get("password")) };
    const missing = Object.fromEntries(fields.filter((f) => !sent[f].trim()).map((f) => [f, t(f === "login" ? "form.enter.username" : "form.enter.password")]));
    if (Object.keys(missing).length) {
      show(missing);
      return;
    }
    try {
      await login.mutateAsync({ login: sent.login.trim(), password: sent.password });
    } catch (err) {
      // One message for every credential problem: the server never says which part was wrong.
      setFormError(isApiError(err, "invalid_credentials") ? t("login.invalid") : signInError(t, err, i18n.language));
    }
  }

  return (
    <AuthLayout title={t("login.title")}>
      <FormAlert message={formError} />
      {(passkeyEnabled || telegramUrl) && (
        <div className="login-methods">
          {passkeyEnabled && (
            <Suspense fallback={<div className="login-method-placeholder" aria-hidden="true" />}>
              <PasskeySignIn onError={setFormError} />
            </Suspense>
          )}
          {telegramUrl && <TelegramLoginButton authUrl={telegramUrl} intent="login" />}
        </div>
      )}
      {passwordEnabled && others && (
        <>
          <p className="or-divider">{t("login.or")}</p>
          <Button
            variant="ghost"
            className="login-password-toggle"
            aria-expanded={passwordOpen}
            aria-controls={formId}
            onClick={() => setExpanded((v) => !v)}
          >
            {t("login.usePassword")}
          </Button>
        </>
      )}
      {passwordOpen && (
        <form id={formId} noValidate onSubmit={onSubmit} aria-label={t("login.title")} className="login-password">
          <TextField
            ref={(el) => {
              loginRef.current = el;
              loginField(el);
            }}
            id="username"
            name="username"
            label={t("login.login")}
            error={errors.login}
            // Not "username webauthn": with it Chrome fills nothing by itself (KIN-383). The passkey has its own button.
            autoComplete="username"
            autoCapitalize="none"
            spellCheck={false}
            onChange={() => clear("login")}
          />
          <PasswordField
            ref={register("password")}
            id="current-password"
            name="password"
            label={t("login.password")}
            error={errors.password}
            autoComplete="current-password"
            onChange={() => clear("password")}
          />
          <Button
            type="submit"
            variant={others ? "secondary" : "primary"}
            className="login-submit"
            loading={login.isPending}
            loadingText={t("form.submitting")}
          >
            {t("login.submit")}
          </Button>
        </form>
      )}
      {passkeyInBrowser && (
        <div className="login-methods">
          <p>{t("login.miniAppPasskey")}</p>
          <Button variant={passwordEnabled || telegramUrl ? "secondary" : "primary"} onClick={() => openLink(`${window.location.origin}/`)}>
            {t("login.openInBrowser")}
          </Button>
        </div>
      )}
    </AuthLayout>
  );
}

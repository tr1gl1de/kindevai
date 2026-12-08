import { lazy, Suspense, useEffect, useId, useRef, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../api/client";
import { Button } from "../../ui/Button";
import { TextField } from "../../ui/Field";
import { FormAlert, PageHeading } from "../../ui/feedback";
import { Kibi } from "../../ui/Kibi";
import { useFieldErrors } from "../../ui/form";
import { useLogin } from "./api";
import { signInError } from "./signInError";
import { webauthnSupported } from "./webauthn";
import { useAuthMethods } from "../telegram/queries";
import { TelegramLoginButton } from "../telegram/TelegramLoginButton";
import { AuthLayout } from "./AuthLayout";

const fields = ["login", "password"] as const;

// KIN-150: the passkey button and autofill load on demand, so the initial bundle stays within its budget.
const PasskeySignIn = lazy(() => import("./PasskeySignIn").then((m) => ({ default: m.PasskeySignIn })));

/**
 * The sign-in page in the Kindevai brand (KIN-151): a passkey first (Honey primary), then Telegram, then login and
 * password, collapsed while another way exists. GET /api/auth/methods decides what is offered; unavailable ways
 * are hidden, not disabled. In the Telegram Mini App the automatic initData sign-in is used instead (App).
 */
export function LoginPage() {
  const { t, i18n } = useTranslation();
  const login = useLogin();
  const methods = useAuthMethods();
  const telegramUrl = methods.data?.telegram?.authUrl;
  const passkeyEnabled = !!methods.data?.passkey && webauthnSupported();
  // An unreachable methods endpoint still leaves the password form: never lock the page.
  const passwordEnabled = methods.data?.password !== false;
  const others = passkeyEnabled || !!telegramUrl;
  const [expanded, setExpanded] = useState(false);
  const passwordOpen = passwordEnabled && (!others || expanded);
  const { errors, show, clear, register } = useFieldErrors(fields);
  const [values, setValues] = useState({ login: "", password: "" });
  const [formError, setFormError] = useState<string>();
  const formId = useId();
  const loginRef = useRef<HTMLInputElement | null>(null);
  const loginField = register("login");

  // Opening the collapsed form moves focus to its first field.
  useEffect(() => {
    if (expanded) loginRef.current?.focus();
  }, [expanded]);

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
      setFormError(isApiError(err, "invalid_credentials") ? t("login.invalid") : signInError(t, err, i18n.language));
    }
  }

  return (
    <AuthLayout>
      <div className="login-hero">
        <Kibi mood="idle" />
        <PageHeading>{t("login.title")}</PageHeading>
        <p className="login-tagline">{t("login.tagline")}</p>
      </div>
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
          <p className="login-divider">{t("login.or")}</p>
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
    </AuthLayout>
  );
}

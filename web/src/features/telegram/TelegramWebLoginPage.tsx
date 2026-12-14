import { useEffect, useRef, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { Link, useLocation, useNavigate } from "react-router";
import { isApiError } from "../../api/client";
import { Button } from "../../ui/Button";
import { PasswordField } from "../../ui/Field";
import { FormAlert, Loading } from "../../ui/feedback";
import { errorMessage } from "../../ui/errors";
import { useFieldErrors } from "../../ui/form";
import { AccountName } from "../identity/accountPassword";
import { AuthLayout } from "../identity/AuthLayout";
import { useMe } from "../identity/api";
import { StepUpDialog } from "../identity/StepUpDialog";
import { stepUpRequired, type StepUpMethod } from "../identity/stepUp";
import { readTgAuthResult, takeTelegramWebIntent, useLinkTelegramWeb, useTelegramWebLogin } from "./api";

/** Messages for the Telegram Login answers; anything else uses the generic error text. */
const webErrorCodes = [
  "telegram_auth_invalid",
  "telegram_auth_expired",
  "telegram_auth_used",
  "telegram_not_linked",
  "telegram_web_disabled",
  "account_disabled",
  "telegram_taken",
  "telegram_already_linked",
  "password_confirmation_unavailable",
] as const;
type WebErrorCode = (typeof webErrorCodes)[number];
const webErrors = new Set<string>(webErrorCodes);

/**
 * /login/telegram: oauth.telegram.org returns here with #tgAuthResult. The value is read once, removed from the
 * address bar and posted unchanged — only when this tab started the flow (see takeTelegramWebIntent); the server
 * verifies it. Signs in, or — when the visitor started from Account —
 * links Telegram after the password is confirmed (a passwordless account confirms in the step-up dialog, KIN-173).
 */
export function TelegramWebLoginPage() {
  const { t } = useTranslation();
  const location = useLocation();
  const navigate = useNavigate();
  const [result] = useState(() => readTgAuthResult(location.hash));
  const [intent] = useState(takeTelegramWebIntent);
  const login = useTelegramWebLogin();
  const started = useRef(false);

  useEffect(() => {
    if (started.current) return; // once, also under StrictMode
    started.current = true;
    if (location.hash) void navigate(location.pathname, { replace: true }); // never leave the result in history
    if (result && intent === "login") {
      login.mutate(result, { onSuccess: () => void navigate("/", { replace: true }) });
    }
  }, [result, intent, login, location.hash, location.pathname, navigate]);

  const message = (err: unknown): string =>
    isApiError(err) && webErrors.has(err.code)
      ? t(`telegramWeb.err_${err.code as WebErrorCode}`)
      : errorMessage(t, err);

  if (!result || !intent) {
    return (
      <AuthLayout title={t("telegramWeb.failedTitle")} mark="error">
        <p role="alert" className="auth-reason">{result ? t("telegramWeb.notStartedHere") : t("telegramWeb.noResult")}</p>
        <BackLinks />
      </AuthLayout>
    );
  }
  if (intent === "link") return <LinkWithPassword result={result} message={message} />;
  return (
    <AuthLayout title={login.isError ? t("telegramWeb.failedTitle") : t("telegramWeb.signingInTitle")} mark={login.isError ? "error" : "kibi"}>
      {!login.isError && <Loading label={t("telegramWeb.signingIn")} />}
      {login.isError && (
        <>
          <p role="alert" className="auth-reason">{message(login.error)}</p>
          {isApiError(login.error, "telegram_not_linked") && <p>{t("telegramWeb.notLinkedHelp")}</p>}
          <BackLinks />
        </>
      )}
    </AuthLayout>
  );
}

function BackLinks() {
  const { t } = useTranslation();
  return (
    <div className="form-actions auth-actions">
      <Link className="button primary" to="/" replace>
        {t("telegramWeb.backToSignIn")}
      </Link>
    </div>
  );
}

const fields = ["password"] as const;

function LinkWithPassword({ result, message }: { result: string; message: (err: unknown) => string }) {
  const { t } = useTranslation();
  const link = useLinkTelegramWeb();
  const me = useMe(true);
  const passwordless = me.data?.hasPassword === false;
  const [password, setPassword] = useState("");
  const [formError, setFormError] = useState<string>();
  const [stepUp, setStepUp] = useState<{ scope: string; methods: StepUpMethod[] }>();
  const { errors, show, clear, register } = useFieldErrors(fields);

  async function submit() {
    try {
      await link.mutateAsync({ tgAuthResult: result, password: passwordless ? "" : password });
    } catch (err) {
      const su = stepUpRequired(err);
      if (su && su.methods.length > 0) setStepUp(su);
      else if (su) setFormError(t("telegramWeb.noStepUpMethod"));
      else if (isApiError(err, "invalid_credentials")) show({ password: t("telegramWeb.passwordWrong") });
      else setFormError(message(err));
    }
  }

  async function onSubmit(ev: FormEvent) {
    ev.preventDefault();
    setFormError(undefined);
    if (!passwordless && !password) {
      show({ password: t("form.required") });
      return;
    }
    await submit();
  }

  return (
    <AuthLayout title={link.isSuccess ? t("telegramWeb.linkedTitle") : t("telegramWeb.linkTitle")}>
      {me.isPending ? (
        <Loading label={t("app.loading")} />
      ) : link.isSuccess ? (
        <>
          <p>{t("telegramWeb.linkedText")}</p>
          <div className="form-actions">
            <Link className="button primary" to="/account/password" replace>
              {t("telegramWeb.backToAccount")}
            </Link>
          </div>
        </>
      ) : (
        <>
          <p>{passwordless ? t("telegramWeb.linkTextStepUp") : t("telegramWeb.linkText")}</p>
          <FormAlert message={formError} />
          <form noValidate onSubmit={onSubmit} aria-label={t("telegramWeb.linkTitle")}>
            {!passwordless && <AccountName />}
            {!passwordless && (
              <PasswordField
                ref={register("password")}
                id="current-password"
                name="password"
                label={t("login.password")}
                error={errors.password}
                autoComplete="current-password"
                value={password}
                onChange={(e) => {
                  setPassword(e.target.value);
                  clear("password");
                }}
              />
            )}
            <div className="form-actions">
              <Button type="submit" variant="primary" loading={link.isPending} loadingText={t("form.submitting")}>
                {passwordless ? t("telegramWeb.linkConfirm") : t("telegramWeb.linkSubmit")}
              </Button>
              <Link className="button" to="/account/password" replace>
                {t("telegramWeb.cancel")}
              </Link>
            </div>
          </form>
        </>
      )}
      {stepUp && (
        <StepUpDialog
          scope={stepUp.scope}
          action={t("telegramWeb.linkAction")}
          methods={stepUp.methods}
          onCancel={() => setStepUp(undefined)}
          onGranted={() => {
            setStepUp(undefined);
            void submit();
          }}
        />
      )}
    </AuthLayout>
  );
}

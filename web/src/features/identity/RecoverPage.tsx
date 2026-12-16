import { useEffect, useRef, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { useLocation, useNavigate } from "react-router";
import { isApiError } from "../../api/client";
import { linkError } from "./signInError";
import { Button } from "../../ui/Button";
import { Checkbox, Radio, RadioGroup } from "../../ui/Choice";
import { PasswordField, TextField } from "../../ui/Field";
import { ErrorState, FormAlert, Loading } from "../../ui/feedback";
import { errorMessage, validationMessage } from "../../ui/errors";
import { FieldGroup } from "../../ui/FieldGroup";
import { formatDateTime } from "../../ui/format";
import { useFieldErrors } from "../../ui/form";
import { AccountName, newPassword } from "./accountPassword";
import { AuthLayout } from "./AuthLayout";
import { isPasskeyCancel } from "./passkey";
import { useRecover, useRecoverWithPasskey, useRecoveryPreview } from "./recoveryApi";
import { webauthnCreateSupported } from "./webauthnCreate";
import { useInMiniApp } from "../telegram/TelegramContext";

const fields = ["password", "passwordRepeat"] as const;

/** How the Owner signs in after recovery: a new password, or (KIN-443, passwordless Owner) a new passkey. */
type Method = "passkey" | "password";

/** Reads the token from the URL fragment once and removes it from the address bar and history. */
function useFragmentToken(): string {
  const location = useLocation();
  const navigate = useNavigate();
  const [token] = useState(() => new URLSearchParams(location.hash.slice(1)).get("token") ?? "");
  useEffect(() => {
    if (location.hash) navigate(location.pathname, { replace: true });
  }, [location.hash, location.pathname, navigate]);
  return token;
}

/**
 * Public page behind the link printed by `ai-platform recover-owner` on the host (KIN-149): the holder sets a new
 * Owner password, revokes the passkeys and unlinks the Telegram account unless kept (KIN-196), and is signed in; every other session of the Owner ends.
 * The Owner may enrol a new passkey instead of setting a password; any current password is then removed (KIN-443).
 */
export function RecoverPage() {
  const { t, i18n } = useTranslation();
  const navigate = useNavigate();
  const token = useFragmentToken();
  const preview = useRecoveryPreview(token);
  const recover = useRecover();
  const recoverPasskey = useRecoverWithPasskey();
  // KIN-456: not inside the Telegram Mini App, whose webviews refuse to create a passkey for our RP ID.
  const miniApp = useInMiniApp();
  const canPasskey = !!preview.data?.passkeyEnrolment && !miniApp && webauthnCreateSupported();
  const [chosen, setChosen] = useState<Method>();
  const method: Method = chosen ?? (canPasskey ? "passkey" : "password");
  const [passkeyName, setPasskeyName] = useState("");
  const { errors, show, clear, register } = useFieldErrors(fields);
  const [values, setValues] = useState({ password: "", passwordRepeat: "" });
  const [keepPasskeys, setKeepPasskeys] = useState(false);
  const [keepTelegram, setKeepTelegram] = useState(false);
  const [formError, setFormError] = useState<string>();
  const [done, setDone] = useState(false);
  const doneHeading = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    if (done) doneHeading.current?.focus();
  }, [done]);

  function validate() {
    const e: Partial<Record<(typeof fields)[number], string>> = {};
    const pwLen = [...values.password].length;
    if (pwLen < 12) e.password = t("validation.password_too_short");
    else if (pwLen > 256) e.password = t("validation.password_too_long");
    else if (values.password.toLowerCase() === preview.data?.login) e.password = t("validation.password_equals_login");
    if (values.password !== values.passwordRepeat) e.passwordRepeat = t("validation.password_mismatch");
    return e;
  }

  async function onSubmitPasskey() {
    if (recoverPasskey.isPending) return; // a double Enter starts one ceremony
    try {
      await recoverPasskey.mutateAsync({ token, name: passkeyName.trim(), keepPasskeys, keepTelegram });
      recoverPasskey.reset();
      setDone(true);
    } catch (err) {
      setFormError(isPasskeyCancel(err) ? t("recover.passkeyCancelled") : errorMessage(t, err));
    }
  }

  async function onSubmit(ev: FormEvent) {
    ev.preventDefault();
    setFormError(undefined);
    if (method === "passkey") return void onSubmitPasskey();
    const e = validate();
    if (Object.keys(e).length) {
      show(e);
      return;
    }
    try {
      await recover.mutateAsync({ token, password: values.password, keepPasskeys, keepTelegram });
      recover.reset();
      setValues({ password: "", passwordRepeat: "" });
      setDone(true);
    } catch (err) {
      if (isApiError(err, "validation") && err.field === "password")
        show({ password: validationMessage(t, err.detail) ?? t("errors.unknown") });
      else setFormError(errorMessage(t, err));
    }
  }

  const set = (f: (typeof fields)[number]) => (e: { target: { value: string } }) => {
    setValues((v) => ({ ...v, [f]: e.target.value }));
    clear(f);
  };
  const passkeys = preview.data?.passkeys ?? [];
  const telegram = preview.data?.telegram;
  const toSignIn = { to: "/", label: t("login.backToSignIn") };

  return (
    <AuthLayout title={t("recover.title")} mark={!token || (preview.isError && !done) ? "none" : "kibi"}>
      {!token && <ErrorState title={t("login.linkInvalidTitle")} message={t("recover.recovery_invalid")} back={toSignIn} />}
      {token && preview.isPending && <Loading />}
      {token && preview.isError && !done && <ErrorState title={linkError(preview.error, "recovery_") ? t("login.linkInvalidTitle") : undefined} message={errorMessage(t, preview.error)} back={toSignIn} />}
      {done && (
        <section className="card secret" aria-labelledby="recover-done">
          <h2 id="recover-done" ref={doneHeading} tabIndex={-1}>
            {t("recover.doneTitle")}
          </h2>
          <p>{t(method === "passkey" ? "recover.doneTextPasskey" : "recover.doneText")}</p>
          {method === "passkey" && (!keepPasskeys || passkeys.length === 0) && <p className="warning">{t("recover.doneOnePasskey")}</p>}
          <p>{t("recover.doneReview")}</p>
          <div className="form-actions">
            <Button variant="primary" onClick={() => navigate("/audit/review", { replace: true })}>
              {t("recover.reviewChanges")}
            </Button>
            <Button onClick={() => navigate("/", { replace: true })}>
              {t("recover.toDashboard")}
            </Button>
          </div>
        </section>
      )}
      {preview.data && !done && (
        <>
          <p>
            {t(canPasskey ? "recover.introChoice" : "recover.intro", {
              login: preview.data.login,
              date: formatDateTime(preview.data.expiresAt, i18n.language),
            })}
          </p>
          <FormAlert message={formError} />
          <form noValidate onSubmit={onSubmit} aria-label={t("recover.title")}>
            <AccountName login={preview.data.login} />
            {canPasskey && (
              <RadioGroup<Method>
                legend={t("recover.methodLegend")}
                name="method"
                value={method}
                onValueChange={(v) => {
                  setChosen(v);
                  setFormError(undefined);
                }}
              >
                <Radio value="passkey" note={t("recover.methodPasskeyHint")}>
                  {t("recover.methodPasskey")}
                </Radio>
                <Radio value="password">{t("recover.methodPassword")}</Radio>
              </RadioGroup>
            )}
            {method === "passkey" ? (
              <TextField
                id="passkey-name"
                name="passkey-name"
                label={t("recover.passkeyName")}
                hint={t("recover.passkeyNameHint")}
                maxLength={64}
                autoComplete="off"
                value={passkeyName}
                onChange={(e) => setPasskeyName(e.target.value)}
              />
            ) : (
              <>
                <PasswordField
                  ref={register("password")}
                  id="new-password"
                  name="new-password"
                  label={t("recover.password")}
                  hint={t("invite.passwordHint")}
                  error={errors.password}
                  {...newPassword}
                  value={values.password}
                  onChange={set("password")}
                />
                <PasswordField
                  ref={register("passwordRepeat")}
                  id="new-password-repeat"
                  name="new-password-repeat"
                  label={t("invite.passwordRepeat")}
                  error={errors.passwordRepeat}
                  {...newPassword}
                  value={values.passwordRepeat}
                  onChange={set("passwordRepeat")}
                />
              </>
            )}
            {passkeys.length > 0 && (
              <FieldGroup layout="spaced" legend={t("recover.passkeysTitle")}>
                <p>{t("recover.passkeysKept")}</p>
                <ul>
                  {passkeys.map((k) => (
                    <li key={k.id}>
                      {k.name}{" "}
                      <span className="muted">{t("recover.passkeyAdded", { date: formatDateTime(k.createdAt, i18n.language) })}</span>
                    </li>
                  ))}
                </ul>
                <Checkbox checked={keepPasskeys} onCheckedChange={(on) => setKeepPasskeys(on)}>
                  {t("recover.keepPasskeys")}
                </Checkbox>
              </FieldGroup>
            )}
            {telegram && (
              <FieldGroup layout="spaced" legend={t("recover.telegramTitle")}>
                <p>{t("recover.telegramRemoved")}</p>
                <ul>
                  <li>
                    {telegram.username ? `@${telegram.username} · ` : ""}
                    {t("recover.telegramId", { id: telegram.id })}{" "}
                    <span className="muted">{t("recover.telegramLinked", { date: formatDateTime(telegram.linkedAt, i18n.language) })}</span>
                  </li>
                </ul>
                <Checkbox checked={keepTelegram} onCheckedChange={(on) => setKeepTelegram(on)}>
                  {t("recover.keepTelegram")}
                </Checkbox>
              </FieldGroup>
            )}
            {method === "passkey" && preview.data.hasPassword && <p className="warning">{t("recover.passwordRemovedNotice")}</p>}
            <div className="form-actions">
              <Button type="submit" variant="primary" loading={recover.isPending || recoverPasskey.isPending} loadingText={t("form.submitting")}>
                {t(method === "passkey" ? "recover.submitPasskey" : "recover.submit")}
              </Button>
            </div>
          </form>
        </>
      )}
    </AuthLayout>
  );
}

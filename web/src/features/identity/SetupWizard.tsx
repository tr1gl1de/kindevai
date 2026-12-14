import { useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { useNavigate } from "react-router";
import { isApiError } from "../../api/client";
import { Button } from "../../ui/Button";
import { PasswordField, TextField } from "../../ui/Field";
import { SecretField } from "../../ui/SecretField";
import { Command } from "../../ui/Command";
import { FormAlert } from "../../ui/feedback";
import { errorMessage, validationMessage } from "../../ui/errors";
import { useFieldErrors, type FieldErrors } from "../../ui/form";
import { useNotify } from "../../ui/notify";
import { keys, useCompleteSetup, useLogin } from "./api";
import { newPassword } from "./accountPassword";
import { AuthLayout } from "./AuthLayout";

const fields = ["token", "login", "password", "passwordRepeat", "platformName"] as const;
type F = (typeof fields)[number];

const loginRe = /^[a-z0-9][a-z0-9._-]{2,63}$/;

export function SetupWizard() {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const navigate = useNavigate();
  const setup = useCompleteSetup();
  const login = useLogin();
  const notify = useNotify();
  const { errors, show, clear, register } = useFieldErrors(fields);
  const [values, setValues] = useState<Record<F, string>>({ token: "", login: "", password: "", passwordRepeat: "", platformName: "" });
  // Announced once per submit (role="alert"); field details live in each field's description.
  const [formError, setFormError] = useState<string>();
  const fieldErrors = (e: FieldErrors<F>) => {
    show(e);
    setFormError(t("form.summary", { count: Object.keys(e).length }));
  };
  const busy = setup.isPending || login.isPending;

  const set = (f: F) => (e: { target: { value: string } }) => {
    setValues((v) => ({ ...v, [f]: e.target.value }));
    clear(f);
  };

  function validate(): FieldErrors<F> {
    const e: FieldErrors<F> = {};
    const lg = values.login.trim().toLowerCase();
    if (!values.token.trim()) e.token = t("form.required");
    if (!loginRe.test(lg)) e.login = t("validation.login_format");
    const pwLen = [...values.password].length;
    if (pwLen < 12) e.password = t("validation.password_too_short");
    else if (pwLen > 256) e.password = t("validation.password_too_long");
    else if (values.password.toLowerCase() === lg) e.password = t("validation.password_equals_login");
    if (values.password !== values.passwordRepeat) e.passwordRepeat = t("validation.password_mismatch");
    const name = values.platformName.trim();
    if (!name || [...name].length > 80) e.platformName = t("validation.platform_name_format");
    return e;
  }

  async function onSubmit(ev: FormEvent) {
    ev.preventDefault();
    setFormError(undefined);
    const e = validate();
    if (Object.keys(e).length) {
      fieldErrors(e);
      return;
    }
    const creds = { login: values.login.trim(), password: values.password };
    try {
      await setup.mutateAsync({ token: values.token.trim(), ...creds, platformName: values.platformName.trim() });
    } catch (err) {
      if (isApiError(err, "invalid_setup_token")) {
        fieldErrors({ token: t("setup.invalidToken") });
      } else if (isApiError(err, "setup_completed")) {
        notify(t("setup.completed"));
        await qc.invalidateQueries({ queryKey: keys.setup });
      } else if (isApiError(err, "validation") && err.field && fields.includes(err.field as F)) {
        fieldErrors({ [err.field]: validationMessage(t, err.detail) ?? t("errors.unknown") });
      } else {
        setFormError(errorMessage(t, err));
      }
      return;
    }
    // Owner created: sign in with the same credentials so the operator lands in the dashboard. If that fails,
    // the account still exists — say so on the sign-in page instead of showing a setup error.
    try {
      await login.mutateAsync(creds);
    } catch {
      notify(t("setup.createdSignIn"));
      await qc.invalidateQueries({ queryKey: keys.setup });
      return;
    }
    await qc.invalidateQueries({ queryKey: keys.setup });
    navigate("/setup"); // KIN-146: continue with the guided setup (project, repository, runner, Telegram)
  }

  return (
    <AuthLayout title={t("setup.title")}>
      <p>{t("setup.intro")}</p>
      <div className="setup-token-help">
        <p>{t("setup.tokenRun")}</p>
        <Command command="ai-platform setup-token" copyLabel={t("setup.copyCommand")} failedHint={t("setup.copyFailed")} />
        <p>{t("setup.tokenDocker")}</p>
        <Command
          command="docker compose exec cp ai-platform setup-token"
          copyLabel={t("setup.copyCommand")}
          failedHint={t("setup.copyFailed")}
        />
        <p>
          {t("setup.tokenFile")} <code className="cli-path">secrets/setup-token</code>
        </p>
      </div>
      <FormAlert message={formError} />
      <form noValidate onSubmit={onSubmit} aria-label={t("setup.title")}>
        <SecretField
          ref={register("token")}
          label={t("setup.token")}
          hint={t("setup.tokenHint")}
          keepHint
          error={errors.token}
          value={values.token}
          onChange={set("token")}
        />
        <TextField
          ref={register("login")}
          id="username"
          name="username"
          label={t("setup.login")}
          hint={t("setup.loginHint")}
          error={errors.login}
          autoComplete="username"
          autoCapitalize="none"
          spellCheck={false}
          value={values.login}
          onChange={set("login")}
        />
        <PasswordField
          ref={register("password")}
          id="new-password"
          name="new-password"
          label={t("setup.password")}
          hint={t("setup.passwordHint")}
          error={errors.password}
          {...newPassword}
          value={values.password}
          onChange={set("password")}
        />
        <PasswordField
          ref={register("passwordRepeat")}
          id="new-password-repeat"
          name="new-password-repeat"
          label={t("setup.passwordRepeat")}
          error={errors.passwordRepeat}
          {...newPassword}
          value={values.passwordRepeat}
          onChange={set("passwordRepeat")}
        />
        <TextField
          ref={register("platformName")}
          label={t("setup.platformName")}
          hint={t("setup.platformNameHint")}
          error={errors.platformName}
          autoComplete="organization"
          value={values.platformName}
          onChange={set("platformName")}
        />
        <Button type="submit" variant="primary" loading={busy} loadingText={t("form.submitting")}>
          {t("setup.submit")}
        </Button>
      </form>
    </AuthLayout>
  );
}

import { useState, type FormEvent } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { isApiError } from "../../api/client";
import { Button } from "../../ui/Button";
import { PasswordField } from "../../ui/Field";
import { FormAlert } from "../../ui/feedback";
import { errorMessage, validationMessage } from "../../ui/errors";
import { useFieldErrors, type FieldErrors } from "../../ui/form";
import { AccountName, newPassword } from "./accountPassword";
import { keys as identityKeys } from "./api";
import { useChangePassword } from "./accountsApi";
import { StepUpDialog } from "./StepUpDialog";
import { stepUpRequired, type StepUpMethod } from "./stepUp";

const fields = ["current", "next", "repeat"] as const;
type F = (typeof fields)[number];

interface Props {
  temporary: boolean;
  /** Passwordless account (KIN-170): no current password; the server asks for a step-up instead. */
  firstPassword?: boolean;
  onDone: (firstPassword: boolean) => void;
}

/**
 * Current + new + repeat password form, shared by the forced first-sign-in screen and the account page. A passwordless
 * account sets its first password with new + repeat only, confirmed in the step-up dialog (Telegram/passkey).
 */
export function ChangePasswordForm({ temporary, firstPassword = false, onDone }: Props) {
  const { t } = useTranslation();
  const change = useChangePassword();
  const qc = useQueryClient();
  const { errors, show, clear, register } = useFieldErrors(fields);
  const [values, setValues] = useState<Record<F, string>>({ current: "", next: "", repeat: "" });
  const [formError, setFormError] = useState<string>();
  const [stepUp, setStepUp] = useState<{ scope: string; methods: StepUpMethod[] }>();
  const set = (f: F) => (e: { target: { value: string } }) => {
    setValues((v) => ({ ...v, [f]: e.target.value }));
    clear(f);
  };
  const fieldErrors = (e: FieldErrors<F>) => {
    show(e);
    setFormError(t("form.summary", { count: Object.keys(e).length }));
  };

  async function onSubmit(ev: FormEvent) {
    ev.preventDefault();
    setFormError(undefined);
    const e: FieldErrors<F> = {};
    if (!firstPassword && !values.current) e.current = t("form.required");
    const n = [...values.next].length;
    if (n < 12) e.next = t("validation.password_too_short");
    else if (n > 256) e.next = t("validation.password_too_long");
    else if (!firstPassword && values.next === values.current) e.next = t("validation.password_reused");
    if (values.repeat !== values.next) e.repeat = t("validation.password_mismatch");
    if (Object.keys(e).length) {
      fieldErrors(e);
      return;
    }
    await save();
  }

  async function save() {
    try {
      await change.mutateAsync({ currentPassword: firstPassword ? "" : values.current, newPassword: values.next });
      onDone(firstPassword);
    } catch (err) {
      const su = stepUpRequired(err);
      if (su) setStepUp(su);
      else if (isApiError(err, "password_already_set")) {
        // Set meanwhile from another session: reload the account so the form asks for the current password.
        setFormError(t("account.alreadySet"));
        void qc.invalidateQueries({ queryKey: identityKeys.me });
      }
      else if (isApiError(err, "invalid_credentials")) fieldErrors({ current: t("account.wrongCurrent") });
      else if (isApiError(err, "validation") && err.field === "newPassword")
        fieldErrors({ next: validationMessage(t, err.detail) ?? t("errors.unknown") });
      else setFormError(errorMessage(t, err));
    }
  }

  return (
    <>
      <FormAlert message={formError} />
      <form noValidate onSubmit={onSubmit} aria-label={t("account.title")}>
        <AccountName />
        {!firstPassword && (
          <PasswordField
            ref={register("current")}
            id="current-password"
            name="current-password"
            label={temporary ? t("account.currentTemporary") : t("account.current")}
            error={errors.current}
            autoComplete="current-password"
            value={values.current}
            onChange={set("current")}
          />
        )}
        <PasswordField
          ref={register("next")}
          id="new-password"
          name="new-password"
          label={t("account.new")}
          hint={firstPassword ? t("account.firstHint") : t("account.newHint")}
          error={errors.next}
          {...newPassword}
          value={values.next}
          onChange={set("next")}
        />
        <PasswordField
          ref={register("repeat")}
          id="new-password-repeat"
          name="new-password-repeat"
          label={t("account.repeat")}
          error={errors.repeat}
          {...newPassword}
          value={values.repeat}
          onChange={set("repeat")}
        />
        <div className="form-actions">
          <Button type="submit" variant="primary" loading={change.isPending} loadingText={t("form.submitting")}>
            {t("account.submit")}
          </Button>
        </div>
      </form>
      {stepUp && (
        <StepUpDialog
          scope={stepUp.scope}
          action={t("account.firstAction")}
          methods={stepUp.methods}
          onCancel={() => setStepUp(undefined)}
          onGranted={() => {
            setStepUp(undefined);
            void save();
          }}
        />
      )}
    </>
  );
}

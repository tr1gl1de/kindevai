import type { TFunction } from "i18next";
import { validationMessage } from "../../ui/errors";

/** Message for a field-level validation code from the integrations API. */
export function fieldError(t: TFunction, code: string | undefined, field?: string): string {
  if (code === "required") return field ? t(`form.enter.${field}`, { defaultValue: t("form.required") }) : t("form.required");
  return validationMessage(t, code) ?? t("errors.unknown");
}

import type { TFunction } from "i18next";
import type { en } from "../../i18n/locales/en";
import { validationMessage } from "../../ui/errors";

/** A key of `form.enter`: a typo fails tsc instead of silently falling back to "Fill in this field". */
export type EnterField = keyof (typeof en)["form"]["enter"];

/**
 * Message for a field-level validation code from the integrations API. The dynamic `form.enter.${field}` keys are for
 * lazily loaded pages only: they are not in the first-visit core catalogue (i18n/core.ts).
 */
export function fieldError(t: TFunction, code: string | undefined, field?: EnterField): string {
  if (code === "required") return field ? t(`form.enter.${field}`, { defaultValue: t("form.required") }) : t("form.required");
  return validationMessage(t, code) ?? t("errors.unknown");
}

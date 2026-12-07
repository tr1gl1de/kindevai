import { en } from "./locales/en";
import { ru } from "./locales/ru";

/**
 * Both catalogues at once, for tests and tooling only. The app never imports this module: createI18n loads just the
 * language in use (KIN-161), so a catalogue does not weigh on the initial bundle.
 */
export const resources = {
  en: { translation: en },
  ru: { translation: ru },
} as const;

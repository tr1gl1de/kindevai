import { en } from "./locales/en";
import { ru } from "./locales/ru";
import { securityEn } from "./locales/security.en";
import { securityRu } from "./locales/security.ru";

/**
 * Both catalogues at once, for tests and tooling only. The app never imports this module: createI18n loads just the
 * language in use (KIN-161), so a catalogue does not weigh on the initial bundle.
 */
export const resources = {
  en: { translation: en, security: securityEn },
  ru: { translation: ru, security: securityRu },
} as const;

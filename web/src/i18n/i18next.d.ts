import "i18next";
import type { en } from "./locales/en";
import type { securityEn } from "./locales/security.en";

declare module "i18next" {
  interface CustomTypeOptions {
    defaultNS: "translation";
    resources: { translation: typeof en; security: typeof securityEn };
  }
}

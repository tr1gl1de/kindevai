import "i18next";
import type { terminalPanelEn } from "../features/runners/terminal/messages";
import type { en } from "./locales/en";

declare module "i18next" {
  interface CustomTypeOptions {
    defaultNS: "translation";
    // terminalPanel: added by the lazily loaded runner terminal (KIN-140), not part of the first-visit catalogue.
    resources: { translation: typeof en; terminalPanel: typeof terminalPanelEn };
  }
}

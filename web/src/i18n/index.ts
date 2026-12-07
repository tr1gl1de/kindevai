import { createInstance, type BackendModule, type i18n as I18n } from "i18next";
import LanguageDetector from "i18next-browser-languagedetector";
import { initReactI18next } from "react-i18next";

export type Locale = "en" | "ru";
export const LOCALES: readonly Locale[] = ["en", "ru"];
export const LOCALE_STORAGE_KEY = "kindevai.locale";

/** KIN-161: each catalogue is its own chunk, loaded when its language is used (one of them at start-up). */
const catalogues: Record<Locale, () => Promise<object>> = {
  en: () => import("./locales/en").then((m) => m.en),
  ru: () => import("./locales/ru").then((m) => m.ru),
};

/**
 * KIN-151: namespaces of pages that are themselves lazy keep their strings out of the start-up catalogue; a page
 * asks for one with useTranslation("<namespace>") and suspends until it has arrived.
 */
const namespaces: Record<string, Record<Locale, () => Promise<object>>> = {
  security: {
    en: () => import("./locales/security.en").then((m) => m.securityEn),
    ru: () => import("./locales/security.ru").then((m) => m.securityRu),
  },
};

const lazyCatalogues: BackendModule = {
  type: "backend",
  init() {},
  read(lng, ns, done) {
    const set = ns === "translation" ? catalogues : namespaces[ns];
    const load = set?.[lng as Locale];
    if (!set || !load) return done(null, {});
    // A Russian catalogue that fails to arrive falls back to English text rather than raw keys.
    const withFallback = lng === "en" ? load() : load().catch(() => set.en());
    withFallback.then(
      (c) => done(null, c as Record<string, unknown>),
      (e: unknown) => done(e instanceof Error ? e : new Error(String(e)), false),
    );
  },
};

/** English backs up every language but Russian, whose catalogue is complete (i18n.test.tsx): Russian users never
 *  download the English one. */
const fallback = (code?: string) => (code?.toLowerCase().startsWith("ru") ? ["ru"] : ["en"]);

/**
 * Creates an isolated i18next instance. Language order: explicit `lng` (tests), the user's saved choice,
 * then the browser language; anything unsupported falls back to English.
 */
export async function createI18n(opts: { lng?: string } = {}): Promise<I18n> {
  const instance = createInstance();
  instance.on("languageChanged", (lng) => {
    document.documentElement.lang = instance.resolvedLanguage ?? lng;
  });
  await instance
    .use(lazyCatalogues)
    .use(LanguageDetector)
    .use(initReactI18next)
    .init({
      lng: opts.lng,
      fallbackLng: fallback,
      supportedLngs: LOCALES,
      nonExplicitSupportedLngs: true,
      load: "languageOnly",
      interpolation: { escapeValue: false }, // React already escapes
      returnNull: false,
      detection: {
        order: ["localStorage", "navigator"],
        lookupLocalStorage: LOCALE_STORAGE_KEY,
        caches: ["localStorage"],
      },
    });
  return instance;
}

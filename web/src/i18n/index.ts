import { createInstance, type BackendModule, type i18n as I18n, type LanguageDetectorModule } from "i18next";
import { initReactI18next } from "react-i18next";

export type Locale = "en" | "ru";
export const LOCALES: readonly Locale[] = ["en", "ru"];
export const LOCALE_STORAGE_KEY = "kindevai.locale";

type Catalogue = Record<string, unknown>;
type Part = "core" | "rest";

/**
 * KIN-161: each catalogue is its own chunk, loaded when its language is used. KIN-174: and it is split in two at build
 * time (tooling/catalogueSplit.ts, core keys in ./core.ts): the core with the strings of the first visit, the rest
 * loaded with any other page (loadFullCatalogue).
 */
const parts: Record<Locale, Record<Part, () => Promise<{ default: Catalogue }>>> = {
  en: { core: () => import("./locales/en.ts?core"), rest: () => import("./locales/en.ts?rest") },
  ru: { core: () => import("./locales/ru.ts?core"), rest: () => import("./locales/ru.ts?rest") },
};

function loadPart(lng: string, part: Part): Promise<Catalogue> {
  const load = parts[lng as Locale]?.[part];
  if (!load) return Promise.resolve({});
  const strings = load().then((m) => m.default);
  // A Russian catalogue that fails to arrive falls back to English text rather than raw keys.
  return lng === "en" ? strings : strings.catch(() => parts.en[part]().then((m) => m.default));
}

function merge(into: Catalogue, from: Catalogue): Catalogue {
  for (const [k, v] of Object.entries(from)) {
    const have = into[k];
    into[k] = typeof v === "object" && v && typeof have === "object" && have ? merge({ ...(have as Catalogue) }, v as Catalogue) : v;
  }
  return into;
}

/** A promise that React's `use` reads without suspending once it has settled (React's thenable status field). */
type Tracked = Promise<void>;
const markFulfilled = (p: Tracked) => Object.assign(p, { status: "fulfilled", value: undefined });

interface CatalogueState {
  full: boolean;
  loaded?: Tracked;
}
// Kept on the instance itself: react-i18next hands components a proxy of it, which reads its properties through.
const STATE = Symbol("kindevai.catalogue");
type WithState = I18n & { [STATE]?: CatalogueState };
const settled: Tracked = markFulfilled(Promise.resolve());

function catalogueBackend(state: CatalogueState): BackendModule {
  return {
    type: "backend",
    init() {},
    read(lng, _ns, done) {
      loadPart(lng, "core")
        .then(async (core) => (state.full ? merge({ ...core }, await loadPart(lng, "rest")) : core))
        .then(
          (c) => done(null, c),
          (e: unknown) => done(e instanceof Error ? e : new Error(String(e)), false),
        );
    },
  };
}

/** An object that stays the same for one i18n instance (react-i18next hands components a new proxy of it). */
export function catalogueKey(i18n: I18n): object {
  return (i18n as WithState)[STATE] ?? i18n;
}

/**
 * Loads the rest of the catalogue for every language in use and for any language chosen later. Pages other than
 * sign-in and Overview wait for it (app/App.tsx). Settles at once for an instance not made by createI18n.
 */
export function loadFullCatalogue(i18n: I18n): Tracked {
  const state = (i18n as WithState)[STATE];
  if (!state) return settled;
  if (!state.loaded) {
    state.full = true;
    const done = new Set<string>();
    // The languages whose core is in but not the rest; checked again after loading, in case a language switch
    // finished in between with the core only.
    const pending = () => (i18n.languages ?? []).filter((l) => !done.has(l) && i18n.hasResourceBundle(l, "translation"));
    const topUp = (languages: string[]) =>
      Promise.all(
        languages.map(async (l) => {
          done.add(l);
          i18n.addResourceBundle(l, "translation", await loadPart(l, "rest"), true, true);
        }),
      );
    const loaded: Tracked = topUp(pending())
      .then(() => topUp(pending()))
      .then(() => {
        markFulfilled(loaded);
      });
    state.loaded = loaded;
    // A failed load is retried by the next page that asks.
    loaded.catch(() => {
      state.loaded = undefined;
    });
  }
  return state.loaded;
}

/**
 * Language order: the user's saved choice, then the browser languages (i18next picks the first supported one); the
 * choice is saved on every change. KIN-174: replaces i18next-browser-languagedetector (6 kB) with the same behaviour
 * for the two sources we use.
 */
const detector: LanguageDetectorModule = {
  type: "languageDetector",
  detect() {
    const found: string[] = [];
    try {
      const saved = localStorage.getItem(LOCALE_STORAGE_KEY);
      if (saved) found.push(saved);
    } catch {
      // storage unavailable (privacy mode): fall through to the browser language
    }
    if (typeof navigator !== "undefined") found.push(...(navigator.languages ?? []), ...(navigator.language ? [navigator.language] : []));
    return found.length ? found : undefined;
  },
  cacheUserLanguage(lng) {
    if (lng === "cimode") return;
    try {
      localStorage.setItem(LOCALE_STORAGE_KEY, lng);
    } catch {
      // storage unavailable: the choice lasts for this page only
    }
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
  const state: CatalogueState = { full: false };
  (instance as WithState)[STATE] = state;
  instance.on("languageChanged", (lng) => {
    document.documentElement.lang = instance.resolvedLanguage ?? lng;
  });
  await instance
    .use(catalogueBackend(state))
    .use(detector)
    .use(initReactI18next)
    .init({
      lng: opts.lng,
      fallbackLng: fallback,
      supportedLngs: LOCALES,
      nonExplicitSupportedLngs: true,
      load: "languageOnly",
      interpolation: { escapeValue: false }, // React already escapes
      returnNull: false,
      // Components re-render when the rest of the catalogue arrives (KIN-174).
      react: { bindI18nStore: "added" },
    });
  return instance;
}

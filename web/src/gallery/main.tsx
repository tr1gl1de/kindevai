// KIN-333: the development gallery's entry (gallery.html). The same base styles and fonts as main.tsx, and no server.
import "../styles.css";
import "@fontsource-variable/inter/wght.css";
import "@fontsource-variable/source-serif-4/wght.css";
import "@fontsource-variable/jetbrains-mono/wght.css";
import { createInstance } from "i18next";
import { createRoot } from "react-dom/client";
import { I18nextProvider, initReactI18next } from "react-i18next";
import { MemoryRouter } from "react-router";
import { readLaunch } from "../features/telegram/webapp";
import { applyThemeParams } from "../features/telegram/client";
import { resources } from "../i18n/resources";
import { NotifyProvider } from "../ui/notify";
import { Gallery } from "./Gallery";
import { drawStates } from "./states";

const LOCALE_KEY = "kindevai.locale"; // i18n LOCALE_STORAGE_KEY: that module loads the catalogues the app's way
readLaunch(window.location, applyThemeParams); // Telegram's colours when the address carries them, as in the Mini App
const i18n = createInstance();
i18n.on("languageChanged", (lng) => void (document.documentElement.lang = lng));
await i18n.use(initReactI18next).init({ resources, lng: (localStorage.getItem(LOCALE_KEY) ?? navigator.language).startsWith("ru") ? "ru" : "en", fallbackLng: "en", interpolation: { escapeValue: false } });
drawStates();
// The fonts first: rows of choices wrap otherwise before and after they arrive, and the page would jump.
await Promise.all(["Inter Variable", "Source Serif 4 Variable", "JetBrains Mono Variable"].map((family) => document.fonts.load(`1em "${family}"`, "aя")));
createRoot(document.getElementById("root")!).render(
  <I18nextProvider i18n={i18n}>
    <MemoryRouter>
      <NotifyProvider>
        <Gallery />
      </NotifyProvider>
    </MemoryRouter>
  </I18nextProvider>,
);

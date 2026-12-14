// KIN-373: the entry of the IDE concept (concept.html), for development only: `make concept`. Nothing of the app imports it.
import "../styles.css";
import "@fontsource-variable/nunito-sans/wght.css";
import "@fontsource-variable/jetbrains-mono/wght.css";
import { createInstance } from "i18next";
import { createRoot } from "react-dom/client";
import { I18nextProvider, initReactI18next } from "react-i18next";
import { resources } from "../i18n/resources";
import { NotifyProvider } from "../ui/notify";
import { Concept } from "./Concept";

const i18n = createInstance();
document.documentElement.lang = "ru";
void i18n.use(initReactI18next).init({ resources, lng: "ru", fallbackLng: "en", interpolation: { escapeValue: false } }).then(() =>
  createRoot(document.getElementById("root")!).render(
    <I18nextProvider i18n={i18n}>
      <NotifyProvider>
        <Concept />
      </NotifyProvider>
    </I18nextProvider>,
  ),
);

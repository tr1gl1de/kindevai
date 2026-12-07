// The base stylesheet comes first: feature stylesheets (imported by their components) follow it in the cascade.
import "./styles.css";
// KIN-119: brand fonts from the bundle (Fontsource, OFL-1.1), no font CDN. Variable weight axis, Latin + Cyrillic.
import "@fontsource-variable/nunito-sans/wght.css";
import "@fontsource-variable/jetbrains-mono/wght.css";
import { QueryClientProvider } from "@tanstack/react-query";
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { I18nextProvider } from "react-i18next";
import { BrowserRouter } from "react-router";
import { App } from "./app/App";
import { createQueryClient } from "./app/queryClient";
import { createI18n, LOCALE_STORAGE_KEY } from "./i18n";
import { followTheme, readLaunch, seedLocale, signalReady } from "./features/telegram/webapp";
import { applyTheme, readTheme } from "./ui/theme";

const root = document.getElementById("root");
if (!root) throw new Error("#root element missing");
const telegram = readLaunch();
seedLocale(telegram, LOCALE_STORAGE_KEY);
// KIN-157: the theme picked in the user menu, before the first paint; Telegram sets its own theme instead.
if (!telegram) applyTheme(readTheme());
const i18n = await createI18n();
const queryClient = createQueryClient({
  defaultOptions: { queries: { staleTime: 30_000, refetchOnWindowFocus: true, retry: 1 } },
});
createRoot(root).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <I18nextProvider i18n={i18n}>
        <BrowserRouter>
          <App telegram={telegram} />
        </BrowserRouter>
      </I18nextProvider>
    </QueryClientProvider>
  </StrictMode>,
);
if (telegram) {
  signalReady();
  followTheme();
}

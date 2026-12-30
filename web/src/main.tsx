// The base stylesheet comes first: feature stylesheets (imported by their components) follow it in the cascade.
import "./styles.css";
// KIN-119: brand fonts from the bundle (Fontsource, OFL-1.1), no font CDN. Variable weight axis, Latin + Cyrillic.
import "@fontsource-variable/inter/wght.css";
import "@fontsource-variable/source-serif-4/wght.css";
import "@fontsource-variable/jetbrains-mono/wght.css";
import { QueryClientProvider } from "@tanstack/react-query";
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { I18nextProvider } from "react-i18next";
import { BrowserRouter } from "react-router";
import { App } from "./app/App";
import { createQueryClient } from "./app/queryClient";
import { preloadSignedOut } from "./features/identity/signedOutGate";
import { createI18n, LOCALE_STORAGE_KEY } from "./i18n";
import { loadClient } from "./features/telegram/loadClient";
import { isLaunch, readLaunch, seedLocale } from "./features/telegram/webapp";

preloadSignedOut(isLaunch()); // KIN-605: beside the session probe, not after it
const root = document.getElementById("root");
if (!root) throw new Error("#root element missing");
// KIN-555: the Mini App's theme code is a chunk of its own, fetched only when Telegram opened the app.
const client = isLaunch() ? await loadClient() : null;
const telegram = readLaunch(window.location, client?.applyThemeParams);
seedLocale(telegram, LOCALE_STORAGE_KEY);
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
if (client && telegram) {
  client.signalReady();
  client.followTheme();
  client.followSafeArea();
}

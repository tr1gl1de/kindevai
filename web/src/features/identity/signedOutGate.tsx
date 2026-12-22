// KIN-605: the first load's part of signing in. The screens are a chunk a signed-in person never downloads; what has
// to be said when it will not load is here and in the core catalogue.
import { useEffect, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { ErrorState } from "../../ui/feedback";
import { loadWithReload, safeSession } from "../../ui/loadWithReload";
import { useAuthMethods } from "../telegram/queries";

type Screens = typeof import("./SignedOutScreens");

const RELOADED_KEY = "kindevai.sign-in-reloaded";
/** That the last session probe of this browser answered "signed out": nothing about who it was. */
const SIGNED_OUT_KEY = "kindevai.signed-out";

const screens = () => import("./SignedOutScreens");

/** Notes the session probe's answer: a person, null when signed out, undefined before it answered. */
export function rememberSignedOut(me: object | null | undefined) {
  try {
    if (me === null) localStorage.setItem(SIGNED_OUT_KEY, "1");
    else if (me) {
      localStorage.removeItem(SIGNED_OUT_KEY);
      sessionStorage.removeItem(RELOADED_KEY); // a later release may reload once again
    }
  } catch {
    // storage blocked: the chunk is fetched after the probe
  }
}

/** The request made at start: the gate takes it as its first attempt, so a failure met there is not lost. */
let early: { load: () => Promise<Screens>; chunk: Promise<Screens> } | undefined;

/**
 * At start: a browser that was signed out asks for the screens beside the session probe, not after its answer. So does
 * the Mini App, which signs in with these screens on every first launch and expired session.
 */
export function preloadSignedOut(miniApp: boolean, load: () => Promise<Screens> = screens) {
  try {
    if (!miniApp && !localStorage.getItem(SIGNED_OUT_KEY)) return;
  } catch {
    return; // storage blocked
  }
  early = { load, chunk: load() };
  early.chunk.catch(() => {}); // told by the gate
}

function takeEarly(load: () => Promise<Screens>) {
  if (early?.load !== load) return load();
  const { chunk } = early;
  early = undefined;
  return chunk;
}

export function createSignedOut(load: () => Promise<Screens> = screens, reload: () => void = () => window.location.reload()) {
  let loaded: Screens | undefined; // once here, signing out again shows sign-in at once
  return function SignedOut({ initData, fallback }: { initData?: string; fallback: ReactNode }) {
    const { t } = useTranslation();
    const [chunk, setChunk] = useState(() => loaded);
    const [failed, setFailed] = useState(false);
    useAuthMethods(initData === undefined); // what sign-in asks first, beside its chunk
    useEffect(() => {
      if (chunk) return;
      let live = true;
      // Offline, a reload would end on the browser's own error page.
      loadWithReload(() => takeEarly(load), RELOADED_KEY, reload, safeSession(), () => navigator.onLine).then(
        (m) => {
          loaded = m;
          if (live) setChunk(() => m);
        },
        () => live && setFailed(true),
      );
      return () => {
        live = false;
      };
    }, [chunk]);

    if (failed)
      return (
        <main id="main" className="center">
          <ErrorState message={t("app.loadFailed")} onRetry={reload} />
        </main>
      );
    if (!chunk) return fallback;
    return <chunk.SignedOutScreens initData={initData} />;
  };
}

export const SignedOut = createSignedOut();

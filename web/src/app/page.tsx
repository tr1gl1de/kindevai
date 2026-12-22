import { lazy, type ComponentProps, type ComponentType } from "react";
import { useTranslation } from "react-i18next";
import { catalogueKey, loadFullCatalogue } from "../i18n";

/**
 * KIN-161: every page is its own chunk, fetched when its route is first opened, so the first load carries only the shell
 * and the Overview; admin pages (and later the terminal, KIN-140) load on demand. Sign-in is a chunk too (KIN-605,
 * features/identity/signedOutGate.tsx).
 */
// oxlint-disable-next-line typescript/no-explicit-any -- React.lazy's own bound; each page's props stay checked at its route
export function page<K extends string, M extends Record<K, ComponentType<any>>>(load: () => Promise<M>, name: K, { core = false } = {}) {
  const pick = (m: M) => ({ default: m[name] });
  if (core) return lazy(() => load().then(pick));
  // KIN-174: a page loads together with the rest of the catalogue (its chunk and the strings download in parallel).
  // One lazy component per i18n instance, so a later visit to the page renders at once.
  const perCatalogue = new WeakMap<object, ReturnType<typeof lazy<M[K]>>>();
  return function Page(props: ComponentProps<M[K]>) {
    const { i18n } = useTranslation();
    const key = catalogueKey(i18n);
    let Lazy = perCatalogue.get(key);
    if (!Lazy) {
      const attempt = () => Promise.all([load(), loadFullCatalogue(i18n)]);
      Lazy = lazy(() =>
        attempt().catch(attempt).then( // a second try at once: a short break in the network goes unseen
          ([m]) => pick(m),
          (e: unknown) => {
            // React.lazy keeps a rejection: forget this one so the next visit to the page tries again. Not at once: React
            // renders the page once more to hand the error on, and a new download then would go on for ever (KIN-283).
            setTimeout(() => perCatalogue.delete(key), 1000);
            throw e;
          },
        ),
      );
      perCatalogue.set(key, Lazy);
    }
    return <Lazy {...props} />;
  };
}

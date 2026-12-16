import { useCallback, useEffect, useRef, useState, type ComponentType } from "react";
import { useTranslation } from "react-i18next";
import { setStepUpHandler, type StepUpChallenge } from "../api/client";
import { loadFullCatalogue } from "../i18n";
import { useNotify } from "../ui/notify";

type Prompt = ComponentType<{ challenge: StepUpChallenge; onGranted: () => void; onCancel: () => void }>;

interface Pending {
  id: number;
  challenge: StepUpChallenge;
  resolve: (granted: boolean) => void;
  /** Stops listening to the caller's abort signal. */
  release: () => void;
}

/**
 * KIN-442: answers every 403 step_up_required of the API client with one prompt at a time, and the client then sends
 * the request again once. The prompt and its strings load on the first use (the first visit does not carry them).
 * On Cancel the prompt says, without an error, that nothing was changed. A sensitive grant (KIN-440) also answers the prompts of the
 * same action waiting behind it: the server lets the whole family through for 5 minutes.
 */
export function StepUpHost() {
  const { t, i18n } = useTranslation();
  const notify = useNotify();
  const [queue, setQueue] = useState<Pending[]>([]);
  const [Prompt, setPrompt] = useState<Prompt | null>(null);
  const loading = useRef<Promise<Prompt> | null>(null);
  const last = useRef(0);

  // The queue lives in a ref (the promises are settled outside React's updaters) and is copied to state to render.
  const pending = useRef<Pending[]>([]);
  const settle = useCallback((items: Pending[], granted: boolean) => {
    const done = new Set(items);
    pending.current = pending.current.filter((p) => !done.has(p));
    setQueue(pending.current);
    for (const p of items) {
      p.release();
      p.resolve(granted);
    }
  }, []);

  useEffect(
    () =>
      setStepUpHandler(
        (challenge, signal) =>
          new Promise<boolean>((resolve) => {
            const abort = () => settle([item], false);
            const item: Pending = { id: ++last.current, challenge, resolve, release: () => signal?.removeEventListener("abort", abort) };
            pending.current = [...pending.current, item];
            setQueue(pending.current);
            signal?.addEventListener("abort", abort, { once: true });
          }),
      ),
    [settle],
  );

  const current = queue[0];
  useEffect(() => {
    if (!current || Prompt) return;
    loading.current ??= Promise.all([import("../features/identity/StepUpPrompt"), loadFullCatalogue(i18n)]).then(([m]) => m.StepUpPrompt);
    let live = true;
    loading.current.then(
      (P) => live && setPrompt(() => P),
      () => {
        loading.current = null; // the next prompt tries again
        if (!live) return;
        settle(pending.current, false);
        notify(t("errors.network")); // the prompt's own strings did not load: a core one
      },
    );
    return () => {
      live = false;
    };
  }, [current, Prompt, i18n, notify, t, settle]);

  if (!current || !Prompt) return null;
  const granted = () => {
    const { tier, family } = current.challenge;
    const covered = (p: Pending) => p === current || (tier === "sensitive" && p.challenge.tier === "sensitive" && p.challenge.family === family);
    settle(pending.current.filter(covered), true);
  };
  const cancel = () => settle([current], false); // the prompt has said that nothing was changed
  return <Prompt key={current.id} challenge={current.challenge} onGranted={granted} onCancel={cancel} />;
}

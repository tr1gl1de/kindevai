import { useEffect, useLayoutEffect, useRef, useSyncExternalStore } from "react";
import { createPortal } from "react-dom";
import { useQuery } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { keys, useMe } from "../features/identity/api";
import { BareButton } from "../ui/Button";
import { place } from "../ui/noticeRules";
import { staleSources, subscribe, useLoadFailed } from "../ui/errors";

/**
 * KIN-574: "this may be out of date", once however many reads failed. It lies over the page like the other notices
 * (styles: .notices), so it moves nothing, and stays until the reads succeed. The app mounts it once; its chunk comes
 * with the app, not when the first read fails: then the network may be gone.
 */
export default function StaleNotice() {
  // The gate's two reads (app/App.tsx), looked at here without asking them again. Signed out is an answer: nothing is
  // old on the sign-in page.
  useLoadFailed(useQuery({ queryKey: keys.setup, enabled: false }));
  const me = useMe(false);
  useLoadFailed(me, me.data !== null);
  const sources = useSyncExternalStore(subscribe, staleSources);
  return sources.length > 0 ? createPortal(<Shown retry={() => sources.forEach((r) => void r())} />, document.body) : null;
}

function Shown({ retry }: { retry: () => void }) {
  const { t } = useTranslation();
  const box = useRef<HTMLDivElement>(null);
  // Written into the status region once it is on the page: a region that arrives with its text is not always read.
  const said = useRef<HTMLOutputElement>(null);
  useEffect(() => {
    said.current!.textContent = t("app.stale");
  }, [t]);
  useLayoutEffect(() => {
    const region = box.current!;
    const put = () => place(region);
    put();
    document.addEventListener("focusin", put);
    return () => {
      document.removeEventListener("focusin", put);
      // Gone with the focus on its button: to the page, not nowhere.
      if (region.contains(document.activeElement)) document.getElementById("main")?.focus();
    };
  }, []);
  return (
    <div ref={box} className="notices">
      <div className="notice">
        <output ref={said} className="notice-text" />
        {/* A click leaves the focus where the person was typing. */}
        <BareButton className="notice-action" onMouseDown={(e) => e.preventDefault()} onClick={retry}>
          {t("app.refresh")}
        </BareButton>
      </div>
    </div>
  );
}

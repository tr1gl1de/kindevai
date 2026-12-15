import { Suspense, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { useLocation } from "react-router";
import { Button } from "../ui/Button";
import { Icon } from "../ui/Icon";
import { searchIcon } from "../ui/icons";
import { ChunkErrorBoundary } from "./ChunkErrorBoundary";
import { page } from "./page";

const Palette = page(() => import("../features/palette/Palette"), "Palette");

// On a Mac Cmd+K: there Ctrl+K deletes to the end of the line in every text field.
const mac = /Mac|iP/.test(navigator.platform);

/** By the letter, or by the key's place when the layout has no Latin letters. */
const isPaletteKey = (e: Pick<KeyboardEvent, "ctrlKey" | "metaKey" | "altKey" | "shiftKey" | "key" | "code">) =>
  e[mac ? "metaKey" : "ctrlKey"] && !e.altKey && !e.shiftKey && (/^k$/i.test(e.key) || (e.code === "KeyK" && e.key > "~"));

/**
 * The header's search button and its shortcut (KIN-283). The palette loads with its library when it is first opened. This
 * file is in the first visit, so what can wait is in the palette (closing with the shortcut).
 */
export function Search({ owner }: { owner: boolean }) {
  const { t } = useTranslation();
  // Open for the page it was opened on: any navigation closes it.
  const { key } = useLocation();
  const [openOn, setOpenOn] = useState("");

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      // In the terminal the keys belong to the shell; over a dialog the question in it comes first.
      if (e.defaultPrevented || !isPaletteKey(e) || document.querySelector("dialog[open], .xterm:focus-within")) return;
      e.preventDefault();
      setOpenOn(key);
    };
    addEventListener("keydown", onKey);
    return () => removeEventListener("keydown", onKey);
  }, [key]);

  return (
    <div className="search">
      <Button variant="ghost" data-palette-button onClick={() => setOpenOn(key)}>
        <Icon of={searchIcon} />
        <span>{t("nav.search")}</span>{" "}
        <kbd>{mac ? "⌘K" : "Ctrl K"}</kbd>
      </Button>
      {openOn === key && (
        <ChunkErrorBoundary>
          <Suspense>
            <Palette owner={owner} isPaletteKey={isPaletteKey} onClose={() => setOpenOn("")} />
          </Suspense>
        </ChunkErrorBoundary>
      )}
    </div>
  );
}

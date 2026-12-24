// KIN-561: which screenshots the visual suite compares, in this one place. Every picture stays in the repository's
// history for good, and all screens in all twelve variants were ~240 MB a restyle: so only the core screens are
// compared in every variant. Every screen still opens in every variant and runs all the page checks there.

import { matrix, type Variant } from "./matrix";
import type { Screen } from "./screens";

/** Where every screen is compared: one light and one dark, a desktop and a phone, in the longer language. */
export const pictureVariants = ["desktop-light-ru", "mobile-dark-ru"];

/** Compared in every variant: the main screens, and `gallery`, which shows the shared parts in every theme. */
export const coreScreens = [
  "login", "overview", "projects", "project", "board", "issue", "tasks", "task-chat", "task-decision", "task-steps",
  "talk-question", "inbox", "approval", "blockers", "alerts", "machines", "machine", "github-runners",
  "github-runners-deploy", "agents", "integrations", "audit", "palette", "menu-more", "task-new", "gallery",
];

export function comparesPicture(screen: string, variant: string): boolean {
  return coreScreens.includes(screen) || pictureVariants.includes(variant);
}

/** A renamed or mistyped core screen would quietly lose its pictures: refuse it. */
export function checkCoreScreens(screenNames: string[], core: string[] = coreScreens): void {
  const unknown = core.filter((n) => !screenNames.includes(n));
  if (unknown.length) throw new Error(`core screens that screens.ts does not have: ${unknown.join(", ")}`);
}

/** Why the suite does not open `screen` in `variant` at all, or "". */
export function skipReason(screen: Pick<Screen, "noMiniApp" | "tabBar">, variant: Variant): string {
  if (variant.miniApp && screen.noMiniApp) return "not a Mini App screen";
  if (screen.tabBar && variant.viewport.width >= 1024) return "has no tab bar";
  return "";
}

/** Of `<variant>/<screen>.png` paths, those the suite never compares. The terminal has a project and a picture of its own. */
export function orphanPictures(files: string[], screens: Pick<Screen, "name" | "noMiniApp" | "tabBar">[]): string[] {
  return files.filter((f) => {
    const [dir, file] = f.split("/");
    const name = file!.replace(/\.png$/, "");
    if (dir === "terminal") return name !== "terminal";
    const screen = screens.find((s) => s.name === name);
    const variant = matrix.find((m) => m.name === dir);
    return !(screen && variant && !skipReason(screen, variant) && comparesPicture(name, variant.name));
  });
}

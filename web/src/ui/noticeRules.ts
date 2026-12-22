// What notify.tsx and its lazy half (NoticeToasts.tsx) share: the notice, its times and where it goes (KIN-268, KIN-270).

/** What the user can do about the message: "Undo", "Open". It must be reachable elsewhere too: a notice goes away. */
export interface NoticeAction {
  label: string;
  run: () => void;
}
export interface Notice {
  id: number;
  message: string;
  action?: NoticeAction;
}
/** KIN-574: a notice that stays, at the head of the stack, until what it says is over or the person dismisses it. */
export interface Pinned {
  message: string;
  action: string;
  run: () => void;
  /** The name of the dismiss button. */
  close: string;
  dismiss: () => void;
}
export const MAX = 3;
export const VISIBLE_MS = 6000;
export const ACTION_MS = 10_000;

/**
 * How much of what the user needs next lies under the notices: the focused control weighs most, then every button a
 * form or a dialog ends with.
 */
function covered(region: Element): number {
  const t = region.getBoundingClientRect();
  const under = (el: Element) => {
    const r = el.getBoundingClientRect();
    return !region.contains(el) && r.width > 0 && r.left < t.right && r.right > t.left && r.top < t.bottom && r.bottom > t.top;
  };
  const focused = document.activeElement?.matches("a, button, input, select, textarea") && under(document.activeElement);
  return (focused ? 100 : 0) + [...document.querySelectorAll("form button, .form-actions > *, .dialog-actions > *")].filter(under).length;
}

/** KIN-268: puts the notices on the bottom edge, or on the top one when they cover less there (styles: .notices). */
export function place(region: HTMLElement) {
  const at = (edge: string) => {
    region.dataset.edge = edge;
    return covered(region);
  };
  const bottom = at("bottom");
  if (bottom > 0 && at("top") >= bottom) region.dataset.edge = "bottom";
}


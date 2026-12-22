/**
 * KIN-595: where the person put the focus since the page changed. A page's heading takes the focus to announce the page,
 * but data may bring the heading long after that, when the person is already somewhere else (the talk field).
 * The last press, key or focus of a text field is kept with the address it happened on: the click or Enter that changes the page belongs to
 * the page before it, and the browser's Back and Forward forget it.
 */
let used: { path: string; target: Node; tab: boolean } | undefined;

function note(e: Event) {
  if (e.target instanceof Node) {
    used = { path: window.location.pathname, target: e.target, tab: e instanceof KeyboardEvent && e.key === "Tab" };
  }
}

/** Where one types: the focus that arrives here is meant, however it came (a screen reader and voice control send no key). */
const TEXT_FIELD = "textarea, input:not([type=checkbox], [type=radio], [type=button], [type=submit]), [contenteditable=true]";

// Capture, so that a handler that stops the event or changes the page is told after.
document.addEventListener("pointerdown", note, true);
document.addEventListener("keydown", note, true);
document.addEventListener("focusin", (e) => {
  if (e.target instanceof Element && e.target.matches(TEXT_FIELD)) note(e);
}, true);
window.addEventListener("popstate", () => {
  used = undefined;
});

/** True while the focus stands where the person put it on this page. */
export function personHoldsFocus(): boolean {
  const at = document.activeElement;
  if (!at || at === document.body || !used || used.path !== window.location.pathname) return false;
  // Tab is pressed in one place and lands in the next.
  if (used.tab) return true;
  // A link pressed to change the page may stay on the screen with the focus: the page change wins over it.
  if (at.closest("a")) return false;
  return at.contains(used.target) || (used.target instanceof HTMLLabelElement && used.target.control === at);
}

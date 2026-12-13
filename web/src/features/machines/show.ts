/** Takes the reader to a card of the page: in view and with the focus. */
export function show(selector: string) {
  const card = document.querySelector<HTMLElement>(selector);
  if (!card) return;
  card.tabIndex = -1;
  card.focus({ preventScroll: true });
  card.scrollIntoView?.({ block: "start" });
}

/**
 * jsdom has no HTMLDialogElement.showModal/close: the parts our Dialog relies on (KIN-270). Escape asks the topmost
 * dialog with a cancel event and closes it when nobody prevents that. The focus trap and the inert page are the
 * browser's own and are checked in one (e2e/ui-components.e2e.ts).
 */
const stack: HTMLDialogElement[] = [];

// Tests of files and stylesheets run without a DOM.
if (typeof HTMLDialogElement !== "undefined") {
  HTMLDialogElement.prototype.showModal = function (this: HTMLDialogElement) {
    if (this.open) throw new DOMException("already open", "InvalidStateError");
    this.setAttribute("open", "");
    stack.push(this);
  };
  HTMLDialogElement.prototype.close = function (this: HTMLDialogElement) {
    if (!this.open) return;
    this.removeAttribute("open");
    stack.splice(stack.indexOf(this), 1);
    queueMicrotask(() => this.dispatchEvent(new Event("close")));
  };
  // On window: after every handler of the page, which may have taken the key for itself.
  window.addEventListener("keydown", (e) => {
    if (e.key !== "Escape" || e.defaultPrevented) return;
    const top = stack.filter((d) => d.isConnected).at(-1);
    if (top?.dispatchEvent(new Event("cancel", { cancelable: true }))) top.close();
  });
}

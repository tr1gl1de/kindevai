/** The inert stand-in for a <style> element xterm asks for; its text is CSS that never applies by itself. */
const PLACEHOLDER = "xterm-style";

/**
 * Opens xterm.js without inline style elements (KIN-203). xterm styles its rows, theme and scrollbar through <style>
 * elements it creates in Terminal.open; the app's CSP (default-src 'self', no 'unsafe-inline') rightly refuses them
 * and the browser logs an error for each one. While `open` runs, document.createElement("style") answers a hidden,
 * inert placeholder element instead (xterm only sets its textContent), and the placeholders' rules apply through
 * constructable stylesheets adopted by the document: CSSOM sheets are not subject to the CSP's inline rule, so the
 * policy stays strict for the whole app. Returns the cleanup that removes the adopted sheets again.
 */
export function openWithoutInlineStyles(root: HTMLElement, open: () => void, doc: Document = root.ownerDocument): () => void {
  const own = Object.getOwnPropertyDescriptor(doc, "createElement");
  const create = doc.createElement;
  doc.createElement = function (this: Document, tag: string, options?: ElementCreationOptions) {
    if (tag.toLowerCase() !== "style") return create.call(this, tag, options);
    const el = create.call(this, PLACEHOLDER);
    el.hidden = true;
    return el;
  } as Document["createElement"];
  try {
    open();
  } finally {
    if (own) Object.defineProperty(doc, "createElement", own);
    else delete (doc as { createElement?: unknown }).createElement;
  }
  return adoptStyles(root, doc);
}

/** Mirrors every placeholder under root into an adopted stylesheet and follows its changes until the cleanup. */
function adoptStyles(root: HTMLElement, doc: Document): () => void {
  if (!("adoptedStyleSheets" in doc) || typeof CSSStyleSheet === "undefined" || !("replaceSync" in CSSStyleSheet.prototype)) {
    return () => {};
  }
  const sheets = new Map<Element, { sheet: CSSStyleSheet; text: string }>();
  const mine = () => new Set([...sheets.values()].map((v) => v.sheet));
  const sync = () => {
    const before = mine();
    let changed = false;
    for (const el of root.querySelectorAll(PLACEHOLDER)) {
      const text = el.textContent ?? "";
      const known = sheets.get(el);
      if (known?.text === text) continue;
      const sheet = known?.sheet ?? new CSSStyleSheet();
      try {
        sheet.replaceSync(text);
      } catch {
        // an unparsable rule set: keep the previous one
      }
      sheets.set(el, { sheet, text });
      changed ||= !known;
    }
    for (const el of [...sheets.keys()]) {
      if (!root.contains(el)) {
        sheets.delete(el);
        changed = true;
      }
    }
    if (changed) doc.adoptedStyleSheets = [...doc.adoptedStyleSheets.filter((x) => !before.has(x)), ...mine()];
  };
  // Output rewrites the rows constantly: only mutations that touch a placeholder matter.
  const isStyle = (n: Node | null | undefined) => n?.nodeName.toLowerCase() === PLACEHOLDER;
  const observer = new MutationObserver((records) => {
    const relevant = records.some(
      (r) => isStyle(r.target) || isStyle(r.target.parentNode) || [...r.addedNodes, ...r.removedNodes].some(isStyle),
    );
    if (relevant) sync();
  });
  observer.observe(root, { subtree: true, childList: true, characterData: true });
  sync();
  return () => {
    observer.disconnect();
    const owned = mine();
    doc.adoptedStyleSheets = doc.adoptedStyleSheets.filter((x) => !owned.has(x));
    sheets.clear();
  };
}

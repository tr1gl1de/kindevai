/**
 * xterm.js styles its rows, theme and scrollbar through <style> elements it creates at runtime. The app's CSP
 * (default-src 'self', no 'unsafe-inline') rightly refuses inline style elements, so instead of weakening it for the
 * whole app this mirrors every <style> under root into a constructable stylesheet: CSSOM sheets are not subject to
 * the CSP's inline rule. Returns the cleanup that removes the sheets again.
 */
export function adoptInlineStyles(root: HTMLElement, doc: Document = root.ownerDocument): () => void {
  if (!("adoptedStyleSheets" in doc) || typeof CSSStyleSheet === "undefined" || !("replaceSync" in CSSStyleSheet.prototype)) {
    return () => {};
  }
  const sheets = new Map<HTMLStyleElement, CSSStyleSheet>();
  const owned = () => new Set(sheets.values());
  const sync = () => {
    const before = owned();
    for (const el of root.querySelectorAll("style")) {
      let sheet = sheets.get(el);
      if (!sheet) {
        sheet = new CSSStyleSheet();
        sheets.set(el, sheet);
      }
      try {
        sheet.replaceSync(el.textContent ?? "");
      } catch {
        // an unparsable rule set: keep the previous one
      }
    }
    for (const el of sheets.keys()) if (!root.contains(el)) sheets.delete(el);
    doc.adoptedStyleSheets = [...doc.adoptedStyleSheets.filter((s) => !before.has(s)), ...sheets.values()];
  };
  const observer = new MutationObserver(sync);
  observer.observe(root, { subtree: true, childList: true, characterData: true });
  sync();
  return () => {
    observer.disconnect();
    const mine = owned();
    doc.adoptedStyleSheets = doc.adoptedStyleSheets.filter((s) => !mine.has(s));
    sheets.clear();
  };
}

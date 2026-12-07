// KIN-156: at most one primary action per view or section (Brand System v1.0: Honey marks the one main action).
const SCOPE = "section, form, [role='dialog'], [role='alertdialog'], main";

/**
 * The scopes (sections, forms, dialogs, main) that hold more than one primary button of their own, as
 * "<name>: <labels>"; a button belongs to its closest scope, or to the container when it has none.
 */
export function primaryOverflow(container: HTMLElement): string[] {
  const byScope = new Map<Element, string[]>();
  for (const button of container.querySelectorAll<HTMLElement>(".button.primary")) {
    const scope = button.parentElement?.closest(SCOPE) ?? container;
    byScope.set(scope, [...(byScope.get(scope) ?? []), button.textContent?.trim() ?? ""]);
  }
  return [...byScope.entries()]
    .filter(([, labels]) => labels.length > 1)
    .map(([scope, labels]) => `${scopeName(scope)}: ${labels.join(", ")}`);
}

function scopeName(el: Element): string {
  const labelled = el.getAttribute("aria-labelledby");
  const byId = labelled ? el.ownerDocument.getElementById(labelled.split(" ")[0]!)?.textContent : undefined;
  return el.getAttribute("aria-label") ?? byId ?? el.tagName.toLowerCase();
}

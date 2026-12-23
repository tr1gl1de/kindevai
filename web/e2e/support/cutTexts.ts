import type { Page } from "@playwright/test";

// KIN-632: the texts that were cut or squeezed on these screens, looked at as they are drawn. Each entry is one thing a
// person could not read; an empty list is a screen that reads whole.

const SCREENS = new Set(["alerts", "security-review", "audit", "project", "project-repositories", "project-repositories-many", "machine-limits", "issue", "task-new", "card-new", "gallery-organisms"]);

export const cutTexts = (page: Page, screen: string): Promise<string[]> =>
  SCREENS.has(screen) ? page.evaluate(measure, screen) : Promise.resolve([]);

function measure(screen: string): string[] {
  const bad: string[] = [];
  const all = <T extends HTMLElement>(selector: string) => [...document.querySelectorAll<T>(selector)].filter((x) => x.getClientRects().length > 0);
  const canvas = document.createElement("canvas").getContext("2d")!;
  // A closed select and an empty field cut their words without saying so: the words are measured in the field's font.
  const room = (el: HTMLElement, words: string) => {
    const s = getComputedStyle(el);
    canvas.font = `${s.fontStyle} ${s.fontWeight} ${s.fontSize} ${s.fontFamily}`;
    return el.clientWidth - parseFloat(s.paddingLeft) - parseFloat(s.paddingRight) - canvas.measureText(words).width;
  };
  for (const select of all<HTMLSelectElement>("select")) {
    const words = select.selectedOptions[0]?.text ?? "";
    if (words && room(select, words) < -1) bad.push(`select value cut: ${words}`);
  }
  for (const input of all<HTMLInputElement>(".filter-bar input[placeholder]")) {
    if (room(input, input.placeholder) < -1) bad.push(`placeholder cut: ${input.placeholder}`);
  }
  for (const time of all(".data-list-fact:first-child time")) {
    const fact = time.closest<HTMLElement>(".data-list-fact")!;
    if (fact.scrollWidth > fact.clientWidth + 1) bad.push(`time cut: ${fact.textContent}`);
  }
  // The repositories' table stands beside the chat; elsewhere a wide table may scroll on purpose.
  for (const wrap of screen.startsWith("project-repositories") ? all(".table-wrap") : []) {
    const over = wrap.scrollWidth - wrap.clientWidth;
    if (over > 1) bad.push(`table wider than its place by ${over} px`);
  }
  for (const list of all("dl.details")) {
    const value = list.querySelector("dd");
    if (value && getComputedStyle(list).gridTemplateColumns.split(" ").length === 2 && value.clientWidth < list.clientWidth * 0.4) {
      bad.push(`values squeezed to ${value.clientWidth} of ${list.clientWidth} px`);
    }
  }
  // "8 h 15 min (running)": the figure, and the words after it on a second line at most.
  for (const value of all(".project-kpis .stat-value")) {
    const lines = Math.round(value.getBoundingClientRect().height / parseFloat(getComputedStyle(value).lineHeight));
    if (lines > 2) bad.push(`tile value on ${lines} lines: ${value.textContent}`);
  }
  // A gallery specimen ends before its caption begins.
  for (const chat of all(".gallery-chat")) {
    const over = chat.scrollHeight - chat.clientHeight;
    if (over > 1) bad.push(`gallery chat runs over its caption by ${over} px`);
  }
  return bad;
}

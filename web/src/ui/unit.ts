/** A short unit: fixed text, or a function of the figure so it can follow plural rules ("1 char", "5 chars"; RU "1 шаг", "2 шага", "5 шагов"). */
export type Unit = string | ((n: number) => string);

/** The unit text for a figure; "" when there is no unit. */
export const unitText = (unit: Unit | undefined, n: number): string => (typeof unit === "function" ? unit(n) : (unit ?? ""));

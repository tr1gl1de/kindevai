/**
 * Formatters of numbers and dates, made once per language and options and then shared (KIN-284). Making one takes far
 * longer than using it: a list of 16 tasks made over a hundred, half of the time its page took to appear on a phone.
 * Use these instead of `new Intl.…`; ui/intl.test.ts refuses the others.
 */
const numbers = new Map<string, Intl.NumberFormat>();
const dates = new Map<string, Intl.DateTimeFormat>();

function shared<T>(cache: Map<string, T>, key: string, make: () => T): T {
  let f = cache.get(key);
  if (!f) cache.set(key, (f = make()));
  return f;
}

export const numberFormat = (lng: string, options?: Intl.NumberFormatOptions) =>
  shared(numbers, lng + JSON.stringify(options), () => new Intl.NumberFormat(lng, options));

/** The offset is part of the key: a formatter keeps the time zone it was made in, and a laptop may change its own. */
export const dateFormat = (lng: string, options: Intl.DateTimeFormatOptions) =>
  shared(dates, lng + new Date().getTimezoneOffset() + JSON.stringify(options), () => new Intl.DateTimeFormat(lng, options));

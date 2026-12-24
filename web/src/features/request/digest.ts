// KIN-609: a short mark of a text (FNV-1a and the length), to tell later whether it still is that text. Not a secure hash:
// it only guards a person's own edit against a text that changed under it.
export function digest(text: string): string {
  let h = 0x811c9dc5;
  for (let i = 0; i < text.length; i++) h = Math.imul(h ^ text.charCodeAt(i), 0x01000193);
  return `${text.length}.${(h >>> 0).toString(36)}`;
}

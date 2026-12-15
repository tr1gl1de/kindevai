// KIN-397: the key of one "create" submission. It is made with the form's draft and sent with every try, so a retry
// after a lost answer gets what the first try created instead of a second one. Over plain HTTP the browser has no
// crypto.randomUUID (it needs a secure context), but getRandomValues works everywhere.

export function newRequestKey(): string {
  const bytes = crypto.getRandomValues(new Uint8Array(16));
  return Array.from(bytes, (b) => b.toString(16).padStart(2, "0")).join("");
}

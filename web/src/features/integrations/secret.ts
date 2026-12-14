/** 48 URL-safe random characters from the browser's CSPRNG: a webhook secret nobody has to invent. */
export function generateSecret(): string {
  const bytes = new Uint8Array(36);
  crypto.getRandomValues(bytes);
  return btoa(String.fromCharCode(...bytes)).replaceAll("+", "-").replaceAll("/", "_");
}

import { useSyncExternalStore } from "react";
import { forgetText, onDrafts, placesUnder, readText } from "./textDrafts";

/**
 * KIN-609: the words kept at or under `under` ("" while it is not known who reads: none). For what outlived its field: the
 * thing was decided or is gone, so they are only offered to be read, copied and deleted, never sent.
 */
export function useLeftDrafts(under: string) {
  const all = useSyncExternalStore(onDrafts, () => JSON.stringify(under ? placesUnder(under).map((p) => [p, readText(p)!.text]) : []));
  return (JSON.parse(all) as [string, string][]).map(([place, text]) => ({ place, text, forget: () => forgetText(place, text) }));
}

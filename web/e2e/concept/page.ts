import path from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import { REVIEW, STUCK, WORKING } from "../../src/concept/model";

/** The built prototype: one file, opened from the disk as the owner does. */
const built = pathToFileURL(path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../../build/concept/concept.html")).href;
export const VARIANTS = ["a", "b"] as const;
export const conceptAt = (variant: "a" | "b", address: string, more = "") => `${built}?v=${variant}&bar=0${more}#${address}`;

export const MOMENTS = [
  { n: 1, name: "утро", address: "/" },
  { n: 2, name: "новая-задача", address: "/tasks?new=1" },
  { n: 3, name: "агент-работает", address: `/tasks/${WORKING.id}` },
  { n: 4, name: "проверка", address: `/tasks/${REVIEW.id}` },
  { n: 5, name: "почему-стоит", address: `/tasks/${STUCK.id}` },
] as const;

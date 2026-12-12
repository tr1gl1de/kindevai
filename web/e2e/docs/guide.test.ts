import { readFileSync, readdirSync } from "node:fs";
import path from "node:path";
import { describe, expect, it } from "vitest";
import type { Lang } from "../support/matrix";
import { shots, translate, visibleName } from "./guide";
import { frame } from "./marks";

// KIN-294: the guides of docs/site and their pictures belong together. That the controls exist in the app is checked in
// a browser by `make test-docs-shots`.

const content = path.resolve(import.meta.dirname, "../../../docs/site/content");
const pages = readdirSync(content).filter((f) => f.endsWith(".md"));
const read = (f: string) => readFileSync(path.join(content, f), "utf8");
const langOf = (f: string): Lang => (f.endsWith(".ru.md") ? "ru" : "en");
const pictures = (text: string) => [...text.matchAll(/!\[([^\]]*)\]\(shot:([a-z0-9-]+)\)/g)].map((m) => ({ alt: m[1]!, key: m[2]! }));
const uses = (key: string, lang: Lang) => pages.filter((f) => langOf(f) === lang && pictures(read(f)).some((p) => p.key === key));

describe("the documentation site's pictures", () => {
  it("has a file for every picture, theme and language, and no file nobody shows", () => {
    const files = readdirSync(path.join(content, "assets/screens")).sort();
    const wanted = shots.flatMap((s) => ["light", "dark"].flatMap((th) => ["en", "ru"].map((l) => `${s.key}-${th}-${l}.webp`))).sort();
    expect(files).toEqual(wanted);
  });

  it("shows only pictures that are defined, each with a text alternative", () => {
    const known = new Set(shots.map((s) => s.key));
    for (const f of pages) {
      for (const p of pictures(read(f))) {
        expect(known, `${f}: shot:${p.key}`).toContain(p.key);
        expect(p.alt.length, `${f}: shot:${p.key} needs a text alternative`).toBeGreaterThan(15);
      }
    }
  });

  it("keeps each guide in both languages with the same pictures in the same order", () => {
    for (const f of pages.filter((p) => langOf(p) === "en")) {
      const keys = (t: string) => [...t.matchAll(/\]\(((?:shot|scheme):[a-z0-9-]+)\)/g)].map((m) => m[1]);
      expect({ page: f, pictures: keys(read(f.replace(/\.md$/, ".ru.md"))) }).toEqual({ page: f, pictures: keys(read(f)) });
    }
  });

  // A renamed button changes the picture by itself; the text next to it must follow.
  it.each(shots.flatMap((s) => (["en", "ru"] as const).map((lang) => [s.key, lang] as const)))("names what it numbers: %s (%s)", (key, lang) => {
    const shot = shots.find((s) => s.key === key)!;
    const where = uses(key, lang);
    expect(where, `no ${lang} page shows shot:${key}`).not.toEqual([]);
    const t = translate(lang);
    for (const f of where) {
      const text = read(f).replace(/\s+/g, " ");
      for (const m of shot.marks ?? []) expect(text, `${f} next to shot:${key}`).toContain(visibleName(t(m.key)).replace(/ \($/, ""));
    }
  });
});

describe("frame", () => {
  const page = { width: 1000, height: 800 };
  it("surrounds every box with the same space, in whole pixels", () => {
    expect(frame([{ x: 100.4, y: 50, width: 200, height: 100 }, { x: 80, y: 120, width: 50, height: 60 }], page)).toEqual({ x: 62, y: 32, width: 257, height: 166 });
  });
  it("stays inside the page", () => {
    expect(frame([{ x: 4, y: 0, width: 990, height: 800 }], page)).toEqual({ x: 0, y: 0, width: 1000, height: 800 });
  });
});

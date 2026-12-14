// KIN-374: the catalogue names every icon once, in both languages.
import { describe, expect, it } from "vitest";
import * as lucide from "../ui/icons";
import * as own from "../ui/ownIcons";
import { CATALOG } from "./iconCatalog";

const rows = Object.values(CATALOG).flat();
const twice = (xs: string[]) => xs.filter((x, i) => xs.indexOf(x) !== i);

describe("the catalogue of icons", () => {
  it("has every icon once", () => {
    expect(rows.map(([name]) => name).sort()).toEqual([...Object.keys(lucide), ...Object.keys(own)].sort());
  });

  it("gives no two icons the same meaning", () => {
    expect(twice(rows.map(([, en]) => en.toLowerCase()))).toEqual([]);
    expect(twice(rows.map(([, , ru]) => ru.toLowerCase()).filter((ru) => ru !== "telegram"))).toEqual([]);
  });
});

// KIN-598: what the chunks of the build are called and which modules are merged decides how much of the app a
// returning browser downloads again after a release.
import { describe, expect, it } from "vitest";
import config from "../vite.config";
import { chunkFileNames } from "./chunkNames";

const output = () => config.build?.rolldownOptions?.output as { chunkFileNames: unknown; codeSplitting: { groups: { name: string }[] } };

describe("chunk names", () => {
  it("keeps the name of a lazy page or dialog and gives a shared chunk its hash only", () => {
    // Every lazy page's list of chunks to preload names its files, and that list is part of the first load.
    expect(chunkFileNames({ isDynamicEntry: true })).toBe("assets/[name]-[hash].js");
    expect(chunkFileNames({ isDynamicEntry: false })).toBe("assets/[hash].js");
    expect(output().chunkFileNames).toBe(chunkFileNames);
  });
});

describe("chunk groups", () => {
  // A group that lazy pages import is renamed by an edit of any member, and every page importing it with it: two groups
  // of the first visit's modules made a one-line change re-download up to 13 times more. Before adding a group, measure
  // the files renamed by a one-token edit of a member, before and after.
  it("are only the framework, the shared parts of every page and the section icons", () => {
    expect(output().codeSplitting.groups.map((g) => g.name)).toEqual(["vendor", "ui", "places"]);
  });
});

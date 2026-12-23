// @vitest-environment node
import { readdirSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { checkCoreScreens, comparesPicture, coreScreens, orphanPictures, pictureVariants } from "./pictures";
import { matrix } from "./matrix";
import { screens } from "./screens";

// KIN-561: which pictures the visual suite compares.

const names = screens.map((s) => s.name);

describe("comparesPicture", () => {
  it("compares a core screen in every variant", () => {
    for (const v of matrix) expect(comparesPicture("overview", v.name)).toBe(true);
  });

  it("compares any other screen on the desktop in light and on the phone in dark, both in Russian", () => {
    expect(matrix.map((v) => v.name).filter((v) => comparesPicture("not-found", v))).toEqual(["desktop-light-ru", "mobile-dark-ru"]);
    for (const v of pictureVariants) expect(matrix.map((m) => m.name)).toContain(v);
  });
});

describe("checkCoreScreens", () => {
  it("accepts the set as it is", () => expect(() => checkCoreScreens(names)).not.toThrow());

  it("fails on a name no screen has", () => {
    expect(() => checkCoreScreens(names, [...coreScreens, "overveiw"])).toThrow(/overveiw/);
  });
});

describe("orphanPictures", () => {
  it("finds no picture in the repository that is never compared", () => {
    const dir = fileURLToPath(new URL("../__screenshots__", import.meta.url));
    const files = readdirSync(dir, { recursive: true, encoding: "utf8" }).filter((f) => f.endsWith(".png"));
    expect(files.length).toBeGreaterThan(0);
    expect(orphanPictures(files, screens), "delete these files").toEqual([]);
  });

  it("names the pictures of a screen in a variant the suite skips it in", () => {
    const files = [
      "miniapp-light-en/login.png", // noMiniApp
      "desktop-light-ru/talk-question.png", // a tab bar screen, and no tab bar from 1024 px
      "mobile-light-en/login.png",
      "tablet-light-en/talk-question.png",
    ];
    expect(orphanPictures(files, screens)).toEqual(["miniapp-light-en/login.png", "desktop-light-ru/talk-question.png"]);
  });

  it("names the files the suite never compares: a screen gone, and a variant a screen is not compared in", () => {
    const files = [
      "desktop-light-en/overview.png",
      "desktop-light-ru/not-found.png",
      "desktop-light-en/not-found.png",
      "mobile-dark-ru/gone.png",
      "terminal/terminal.png",
    ];
    expect(orphanPictures(files, screens)).toEqual(["desktop-light-en/not-found.png", "mobile-dark-ru/gone.png"]);
  });
});

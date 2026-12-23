// @vitest-environment node
import { execFileSync } from "node:child_process";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import sharp from "sharp";
import { tidyBaselines } from "./tidyBaselines";

// KIN-561: what `make test-visual-update` does with the pictures it recorded.

const shot = "web/e2e/__screenshots__/desktop-light-ru/overview.png";
let repo: string;

const git = (...args: string[]) => execFileSync("git", ["-C", repo, ...args], { env: { ...process.env, GIT_CONFIG_GLOBAL: "/dev/null", GIT_CONFIG_NOSYSTEM: "1" } });
const read = (path = shot) => readFileSync(join(repo, path));
const write = (bytes: Buffer, path = shot) => writeFileSync(join(repo, path), bytes);
/** A plain picture, encoded as loosely as asked: the same pixels in other bytes. */
const picture = (red: number, compressionLevel = 0) =>
  sharp({ create: { width: 64, height: 64, channels: 3, background: { r: red, g: 0, b: 0 } } }).png({ compressionLevel }).toBuffer();
const pixels = (bytes: Buffer) => sharp(bytes).raw().toBuffer();

beforeEach(async () => {
  repo = mkdtempSync(join(tmpdir(), "tidy-"));
  git("init", "-q");
  git("config", "user.name", "t");
  git("config", "user.email", "t@t");
  mkdirSync(join(repo, "web/e2e/__screenshots__/desktop-light-ru"), { recursive: true });
  write(await picture(10));
  git("add", ".");
  git("commit", "-qm", "one");
});
afterEach(() => rmSync(repo, { recursive: true, force: true }));

it("leaves the committed file alone when the recorded pixels are the same", async () => {
  const committed = read();
  write(await picture(10, 9));
  expect(read()).not.toEqual(committed);
  await tidyBaselines(repo);
  expect(read()).toEqual(committed);
  expect(git("status", "--porcelain").toString()).toBe("");
});

it("replaces the file when the pixels differ, compressed and with the recorded pixels", async () => {
  const recorded = await picture(200);
  write(recorded);
  await tidyBaselines(repo);
  expect(read().length).toBeLessThan(recorded.length);
  expect(await pixels(read())).toEqual(await pixels(recorded));
});

it("compresses a picture the repository does not have yet", async () => {
  const added = "web/e2e/__screenshots__/desktop-light-ru/board.png";
  const recorded = await picture(30);
  write(recorded, added);
  await tidyBaselines(repo);
  expect(read(added).length).toBeLessThan(recorded.length);
});

it("fails for a picture it cannot read, after the others are done", async () => {
  const dir = "web/e2e/__screenshots__/desktop-light-ru";
  write(Buffer.from("not a picture"), `${dir}/a.png`);
  const recorded = await picture(30);
  const others = Array.from({ length: 12 }, (_, i) => `${dir}/b${i}.png`);
  for (const path of others) write(recorded, path);
  await expect(tidyBaselines(repo)).rejects.toThrow();
  expect(others.filter((path) => read(path).length >= recorded.length)).toEqual([]);
});

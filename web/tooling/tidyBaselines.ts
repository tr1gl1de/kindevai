// KIN-561: the last step of `make test-visual-update` (scripts/visual.sh). Every baseline stays in the repository's history
// for good, so a recorded picture is committed as small as it goes without losing a pixel, and one whose pixels did not
// change is not committed again. Runs on the host: node tooling/tidyBaselines.ts (web's own, pinned sharp).
import { execFile } from "node:child_process";
import { readFile, writeFile } from "node:fs/promises";
import { join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { promisify } from "node:util";
import sharp from "sharp";

const run = promisify(execFile);
const shots = "web/e2e/__screenshots__";

async function git(root: string, ...args: string[]): Promise<Buffer> {
  return (await run("git", ["-C", root, ...args], { encoding: "buffer", maxBuffer: 64 * 1024 * 1024 })).stdout;
}

/** Size and pixels, whatever the encoding. */
async function decoded(png: Buffer) {
  const { data, info } = await sharp(png).ensureAlpha().raw().toBuffer({ resolveWithObject: true });
  return { data, size: `${info.width}x${info.height}` };
}

async function samePixels(a: Buffer, b: Buffer): Promise<boolean> {
  const [x, y] = await Promise.all([decoded(a), decoded(b)]);
  return x.size === y.size && x.data.equals(y.data);
}

/** Lossless: no palette. Adaptive filtering made screenshots about 30% bigger. */
const compress = (png: Buffer) => sharp(png).png({ compressionLevel: 9, adaptiveFiltering: false, palette: false }).toBuffer();

async function tidy(root: string, path: string, committed: boolean) {
  const file = join(root, path);
  const recorded = await readFile(file);
  if (committed) {
    const before = await git(root, "show", `HEAD:${path}`);
    if (await samePixels(recorded, before)) return writeFile(file, before);
  }
  const small = await compress(recorded);
  if (small.length < recorded.length) await writeFile(file, small);
}

/** Every picture of the checkout `root` that differs from the committed one. */
export async function tidyBaselines(root: string): Promise<void> {
  const list = async (...args: string[]) => (await git(root, ...args)).toString().split("\0").filter((p) => p.endsWith(".png"));
  const todo = [
    ...(await list("diff", "--name-only", "--diff-filter=M", "-z", "HEAD", "--", shots)).map((p) => [p, true] as const),
    ...(await list("ls-files", "--others", "--exclude-standard", "-z", "--", shots)).map((p) => [p, false] as const),
  ];
  let next = 0;
  const workers = await Promise.allSettled(
    Array.from({ length: 4 }, async () => {
      for (let job; (job = todo[next++]); ) await tidy(root, job[0], job[1]);
    }),
  );
  // Only now: a picture that cannot be read leaves no other half written.
  const failed = workers.find((w) => w.status === "rejected");
  if (failed) throw failed.reason;
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  await tidyBaselines(resolve(fileURLToPath(new URL("../..", import.meta.url))));
}

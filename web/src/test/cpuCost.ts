// KIN-625: how long a piece of test code takes, in a measure that does not depend on the load of the machine. A
// wall-clock bound counts the time other processes had the CPU; this counts the CPU time of the current thread only, and
// divides it by that of a fixed piece of work measured next to it, so a slower or contended core cancels out as well.
import { createLowlight } from "lowlight";

const reference = createLowlight({
  ref: () => ({
    contains: [
      { scope: "number", begin: /\d+/ },
      { scope: "string", begin: /"/, end: /"/ },
      { scope: "keyword", begin: /\bif\b/ },
    ],
  }),
});
const TEXT = 'if (x1 == 42) { say("hello world", 3.14) }\n'.repeat(470);
/** About 80 ms on a developer machine. Long on purpose: thread CPU time advances in steps of a few milliseconds. */
const PASSES = 20;
const pass = () => reference.highlight("ref", TEXT);

async function cpuMs(run: () => unknown): Promise<number> {
  const start = process.threadCpuUsage();
  await run();
  const spent = process.threadCpuUsage(start);
  return (spent.user + spent.system) / 1000;
}

let last: number | undefined;
let warm = false;
async function referenceMs() {
  if (!warm) for (let i = 0; i < PASSES; i++) pass();
  warm = true;
  last = await cpuMs(() => {
    for (let i = 0; i < PASSES; i++) pass();
  });
  return last;
}

/** A cost this many times over its limit is not the noise of a measurement: it is not measured again. */
const HOPELESS = 4;

/**
 * The CPU cost of `run`, in units of the reference work (one unit is about 80 ms on a developer machine). A cost over
 * `limit` is measured again, each time next to a fresh reference, and the best of up to `runs` counts: a run within the
 * limit ends it, because the best can only be lower. `run` must be repeatable.
 */
export async function cpuCost(run: () => unknown, limit: number, runs = 5): Promise<number> {
  let best = (await cpuMs(run)) / (last ?? (await referenceMs()));
  for (let i = 1; i < runs && best > limit && best <= limit * HOPELESS; i++) {
    const unit = await referenceMs();
    best = Math.min(best, (await cpuMs(run)) / unit);
  }
  return best;
}

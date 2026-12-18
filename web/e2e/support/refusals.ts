import type { Screen } from "./screens";

/**
 * KIN-456: the refusal a screen answers its write with on purpose (`expectRefusal`), e.g. 403 step_up_required to open
 * the step-up prompt. The route handler reports what it served; the console check then excuses exactly that answer
 * (method, status, path), once. A second refusal, or any other failure, stays an error.
 */
export class PlannedRefusal {
  private readonly key: string | null;
  private answered = false;
  private pending = 0;

  constructor(screen: Pick<Screen, "write" | "expectRefusal">) {
    const w = screen.write;
    this.key = screen.expectRefusal && w && w.status >= 400 ? `${w.method} ${w.status} ${w.path}` : null;
  }

  /** The route handler answered the screen's write: the first such answer is the planned one. */
  served(method: string, status: number, path: string) {
    if (this.answered || this.key !== `${method} ${status} ${path}`) return;
    this.answered = true;
    this.pending = 1;
  }

  /** Whether a failed response is the planned refusal; true at most once. */
  excuses(method: string, status: number, path: string): boolean {
    if (this.pending === 0 || this.key !== `${method} ${status} ${path}`) return false;
    this.pending = 0;
    return true;
  }
}

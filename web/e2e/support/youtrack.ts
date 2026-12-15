import { execFileSync, spawn, type ChildProcess } from "node:child_process";
import path from "node:path";
import { fileURLToPath } from "node:url";

// KIN-382: the strict YouTrack of the Go tests (internal/integrations/adapters/youtrack/youtracktest) as a program, so that
// the flows meet the same answers: HTTP 400 for what a search does not know, only the requested fields, workflow refusals.

const repo = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..", "..", "..");

export interface YouTrackIssueNow {
  State: string;
  Resolved: boolean;
  Comments: { Text: string }[] | null;
  Tags: string[] | null;
}

export class FakeYouTrack {
  url = "";
  token = "";
  private server?: ChildProcess;

  constructor(private readonly dir: string, private readonly world: object) {}

  async start() {
    const program = path.join(this.dir, "fake-youtrack");
    execFileSync("go", ["build", "-o", program, "./internal/integrations/adapters/youtrack/youtracktest/serve"], { cwd: repo, stdio: "inherit" });
    const server = spawn(program, [], { stdio: ["pipe", "pipe", "inherit"] });
    this.server = server;
    const line = new Promise<string>((done, fail) => {
      server.stdout.once("data", (b: Buffer) => done(b.toString().trim()));
      server.once("exit", () => fail(new Error("the fake YouTrack did not start")));
    });
    server.stdin.on("error", () => {}); // it ended already: the line above says so
    server.stdin.write(JSON.stringify(this.world));
    [this.url = "", this.token = ""] = (await line).split(" ");
  }

  async issue(id: string): Promise<YouTrackIssueNow> {
    return (await (await fetch(`${this.url}/test/issues/${id}`)).json()) as YouTrackIssueNow;
  }

  async stop() {
    const { server } = this;
    if (!server || server.exitCode !== null) return;
    const gone = new Promise((r) => server.once("exit", r));
    server.stdin?.end();
    const late = setTimeout(() => server.kill("SIGKILL"), 5_000);
    await gone;
    clearTimeout(late);
  }
}

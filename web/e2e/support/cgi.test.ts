// @vitest-environment node
import { runCgi } from "./cgi";

// KIN-311: the fake git server of the first-run flow (run by `make test`, not by Playwright).

const sh = (script: string, body: Buffer) => runCgi("sh", ["-c", script], { PATH: process.env.PATH }, body);

describe("runCgi", () => {
  it("gives the program its input and returns its answer", async () => {
    const body = Buffer.alloc(1 << 20, "x");
    expect((await sh("cat", body)).equals(body)).toBe(true);
  });

  it("takes the answer of a program that does not read its input", async () => {
    // Larger than any pipe buffer: writing it fails with EPIPE once the program closed its stdin.
    expect((await sh("exec 0<&-; printf ok", Buffer.alloc(4 << 20))).toString()).toBe("ok");
  });

  it("fails the request when the program cannot be started", async () => {
    await expect(runCgi("/does/not/exist", [], {}, Buffer.alloc(0))).rejects.toThrow("ENOENT");
  });
});

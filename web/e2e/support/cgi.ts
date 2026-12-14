import { spawn } from "node:child_process";

/**
 * Runs a CGI program on a request body and returns what it answered (headers and body, as printed).
 *
 * A program may answer without reading its whole input: git does so when it needs no body or refuses the request. Node then
 * reports EPIPE on the program's stdin, and without a listener that ends the whole test run (KIN-311). The answer says how
 * the request went, so a closed stdin is no error; anything else fails this request only.
 */
export async function runCgi(command: string, args: string[], env: NodeJS.ProcessEnv, body: Buffer): Promise<Buffer> {
  const program = spawn(command, args, { env, stdio: ["pipe", "pipe", "ignore"] });
  const failed = new Promise<never>((_, reject) => {
    program.on("error", reject);
    program.stdin.on("error", (e: NodeJS.ErrnoException) => {
      if (e.code !== "EPIPE") reject(e);
    });
  });
  const answer = async () => {
    const out: Buffer[] = [];
    for await (const part of program.stdout) out.push(part as Buffer);
    return Buffer.concat(out);
  };
  program.stdin.end(body);
  return Promise.race([failed, answer()]);
}

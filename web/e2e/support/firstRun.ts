import { execFileSync, spawn, type ChildProcess } from "node:child_process";
import { createHash, generateKeyPairSync, randomUUID } from "node:crypto";
import { chmodSync, existsSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import http, { type IncomingMessage, type ServerResponse } from "node:http";
import https from "node:https";
import { connect, type AddressInfo } from "node:net";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { runCgi } from "./cgi";

// KIN-282: the world around an empty panel, for e2e/first-run.flow.ts: GitHub (its API, its web page for a new App and its
// git server) and a machine with a Claude Code. Panel and runner are the real binaries; they reach the fake GitHub through
// a proxy that knows nothing else, so the test never leaves this machine.

const repo = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..", "..", "..");
const bin = (name: string) => path.join(repo, "bin", name);
/** What the address check of the runner's traffic answers (KIN-289). */
export const MACHINE_IP = "93.184.215.14";

const REPOSITORY = "acme/online-shop";

const listen = (server: http.Server | https.Server) =>
  new Promise<number>((done) => server.listen(0, "127.0.0.1", () => done((server.address() as AddressInfo).port)));

async function bodyOf(req: IncomingMessage) {
  const parts: Buffer[] = [];
  for await (const part of req) parts.push(part as Buffer);
  return Buffer.concat(parts);
}

export class FakeGitHub {
  /** The App is created on GitHub; it is installed on the repository once the Owner does so. */
  installed = false;
  /** Everything that was written, as "METHOD /path base-or-ref". */
  readonly writes: string[] = [];
  readonly pulls: { number: number; title: string; html_url: string; state: string; head: { ref: string; sha: string }; base: { ref: string } }[] = [];
  readonly certificate: string;
  proxy = "";
  private readonly bare: string;
  private readonly servers: (http.Server | https.Server)[] = [];
  private readonly pem = generateKeyPairSync("rsa", { modulusLength: 2048, publicKeyEncoding: { type: "spki", format: "pem" }, privateKeyEncoding: { type: "pkcs1", format: "pem" } }).privateKey;

  constructor(private readonly dir: string) {
    mkdirSync(dir, { recursive: true });
    this.certificate = path.join(dir, "cert.pem");
    execFileSync("openssl", ["req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "2", "-subj", "/CN=fake-github", "-keyout", path.join(dir, "key.pem"), "-out", this.certificate,
      "-addext", "subjectAltName=DNS:api.github.com,DNS:github.com,DNS:api.ipify.org,DNS:api6.ipify.org,DNS:api64.ipify.org"], { stdio: "ignore" });
    this.bare = path.join(dir, "git", `${REPOSITORY}.git`);
    const work = path.join(dir, "work");
    mkdirSync(work);
    const git = (...args: string[]) =>
      execFileSync("git", ["-c", "user.name=Maria", "-c", "user.email=maria@example.com", "-C", work, ...args], { stdio: "ignore", env: { ...process.env, GIT_CONFIG_GLOBAL: "/dev/null" } });
    git("init", "-b", "main");
    writeFileSync(path.join(work, "README.md"), "# Online shop\n");
    git("add", ".");
    git("commit", "-m", "First commit");
    execFileSync("git", ["clone", "--bare", work, this.bare], { stdio: "ignore" });
    execFileSync("git", ["-C", this.bare, "config", "http.receivepack", "true"]);
  }

  async start() {
    const secure = https.createServer({ key: readFileSync(path.join(this.dir, "key.pem")), cert: readFileSync(this.certificate) }, (req, res) => {
      const host = (req.headers.host ?? "").split(":")[0];
      const answer = host === "api.github.com" ? this.api(req, res) : host === "github.com" ? this.git(req, res) : Promise.resolve(void res.end(MACHINE_IP));
      answer.catch((e: unknown) => res.writeHead(500).end(String(e)));
    });
    const port = await listen(secure);
    const proxy = http.createServer((_req, res) => res.writeHead(403).end());
    proxy.on("connect", (req, socket, head) => {
      socket.on("error", () => undefined);
      if (!/^(api\.github\.com|github\.com|api6?4?\.ipify\.org):443$/.test(req.url ?? "")) return void socket.end("HTTP/1.1 403 Forbidden\r\n\r\n");
      const to = connect(port, "127.0.0.1", () => {
        socket.write("HTTP/1.1 200 OK\r\n\r\n");
        to.write(head);
        to.pipe(socket).pipe(to);
      });
      to.on("error", () => socket.destroy());
    });
    this.proxy = `http://127.0.0.1:${await listen(proxy)}`;
    this.servers.push(secure, proxy);
  }

  stop() {
    for (const s of this.servers) {
      s.closeAllConnections();
      s.close();
    }
  }

  private head(branch: string) {
    try {
      return execFileSync("git", ["-C", this.bare, "rev-parse", "--verify", `refs/heads/${branch}`], { stdio: ["ignore", "pipe", "ignore"] }).toString().trim();
    } catch {
      return "";
    }
  }

  /** What "New branch" on GitHub does. */
  createBranch(name: string) {
    execFileSync("git", ["-C", this.bare, "branch", name, "main"]);
  }

  /** The file as it is on a branch. */
  read(branch: string, file: string) {
    return execFileSync("git", ["-C", this.bare, "show", `${branch}:${file}`]).toString();
  }

  private async api(req: IncomingMessage, res: ServerResponse) {
    const url = new URL(req.url!, "https://api.github.com");
    const raw = (await bodyOf(req)).toString();
    const body = (raw ? JSON.parse(raw) : {}) as Record<string, string>;
    const reply = (status: number, json: unknown) => void res.writeHead(status, { "Content-Type": "application/json" }).end(JSON.stringify(json));
    const repository = { id: 1, name: "online-shop", full_name: REPOSITORY, owner: { login: "acme" }, private: true, archived: false, default_branch: "main" };
    const at = url.pathname;
    const route = `${req.method} ${at}`;
    const own = `/repos/${REPOSITORY}`;
    if (req.method !== "GET" && !at.endsWith("/access_tokens")) this.writes.push(`${route} ${body.base ?? body.ref ?? ""}`.trim());
    if (/^POST \/app-manifests\/[^/]+\/conversions$/.test(route)) return reply(201, { id: 4242, slug: "kindevai-first-run", pem: this.pem, webhook_secret: null });
    if (route === "GET /app") return reply(200, { slug: "kindevai-first-run" });
    if (route === "GET /app/installations") {
      const permissions = { contents: "write", pull_requests: "write", checks: "read", metadata: "read", administration: "write" };
      return reply(200, this.installed ? [{ id: 7, account: { login: "acme" }, html_url: "https://github.com/settings/installations/7", suspended_at: null, permissions }] : []);
    }
    if (route === "POST /app/installations/7/access_tokens") return reply(201, { token: `ghs_${createHash("sha256").update(randomUUID()).digest("hex").slice(0, 36)}`, expires_at: new Date(Date.now() + 3_600_000).toISOString() });
    if (route === "GET /installation/repositories") return reply(200, { total_count: 1, repositories: [repository] });
    if (route === `GET ${own}/installation`) return this.installed ? reply(200, { id: 7 }) : reply(404, { message: "Not Found" });
    if (route === `GET ${own}` || route === "GET /repositories/1") return reply(200, repository);
    if (at.startsWith(`${own}/branches/`)) return this.head(decodeURIComponent(at.slice(`${own}/branches/`.length))) ? reply(200, { protected: false }) : reply(404, { message: "Branch not found" });
    // A private repository on a Free plan has no branch rules (KIN-319): GitHub's answer, word for word.
    if (at.startsWith(`${own}/rules/branches/`)) return reply(403, { message: "Upgrade to GitHub Pro or make this repository public to enable this feature.", documentation_url: "https://docs.github.com/rest/repos/rules#get-rules-for-a-branch", status: "403" });
    if (at.startsWith(`${own}/git/ref/heads/`)) {
      const sha = this.head(decodeURIComponent(at.slice(`${own}/git/ref/heads/`.length)));
      return sha ? reply(200, { object: { type: "commit", sha } }) : reply(404, { message: "Not Found" });
    }
    if (route === `POST ${own}/git/refs`) {
      const branch = body.ref!.replace(/^refs\/heads\//, "");
      if (this.head(branch)) return reply(422, { message: "Reference already exists" });
      execFileSync("git", ["-C", this.bare, "branch", branch, body.sha!]);
      return reply(201, { ref: body.ref });
    }
    if (at.endsWith("/check-runs")) return reply(200, { total_count: 0, check_runs: [] });
    if (route === `GET ${own}/pulls`) return reply(200, this.pulls.filter((p) => p.state === "open" && p.base.ref === url.searchParams.get("base") && url.searchParams.get("head") === `acme:${p.head.ref}`));
    if (route === `POST ${own}/pulls`) {
      const number = this.pulls.length + 1;
      const pull = { number, title: body.title!, html_url: `https://github.com/${REPOSITORY}/pull/${number}`, state: "open", head: { ref: body.head!, sha: this.head(body.head!) }, base: { ref: body.base! } };
      this.pulls.push(pull);
      return reply(201, pull);
    }
    const pull = this.pulls.find((p) => route === `GET ${own}/pulls/${p.number}`);
    return pull ? reply(200, { ...pull, merged: false, mergeable_state: "clean" }) : reply(404, { message: "Not Found" });
  }

  /** Git's own server program, as a CGI script. */
  private async git(req: IncomingMessage, res: ServerResponse) {
    const url = new URL(req.url!, "https://github.com");
    const raw = await bodyOf(req);
    if (url.pathname.endsWith("/git-receive-pack")) this.writes.push(`push ${[...raw.toString("latin1").matchAll(/refs\/heads\/([\w./-]+)/g)].map((m) => m[1]).join(" ")}`);
    const env = {
      PATH: process.env.PATH, GIT_PROJECT_ROOT: path.join(this.dir, "git"), GIT_HTTP_EXPORT_ALL: "1", REMOTE_USER: "app", PATH_INFO: url.pathname, QUERY_STRING: url.search.slice(1),
      REQUEST_METHOD: req.method, CONTENT_TYPE: req.headers["content-type"] ?? "", CONTENT_LENGTH: String(raw.length), HTTP_CONTENT_ENCODING: req.headers["content-encoding"] ?? "",
      GIT_PROTOCOL: String(req.headers["git-protocol"] ?? ""), GIT_CONFIG_GLOBAL: "/dev/null",
    };
    const all = await runCgi("git", ["http-backend"], env, raw);
    const end = all.indexOf("\r\n\r\n");
    const headers = all.subarray(0, end).toString().split("\r\n").map((h) => h.split(": ") as [string, string]);
    const status = Number(headers.find(([k]) => k === "Status")?.[1].split(" ")[0] ?? 200);
    res.writeHead(status, Object.fromEntries(headers.filter(([k]) => k !== "Status"))).end(all.subarray(end + 4));
  }
}

/** Claude Code as the runner uses it: its version, whether it is signed in, and the three roles of a task. */
const CLAUDE = `#!${process.execPath}
const fs = require("node:fs");
const path = require("node:path");
const args = process.argv.slice(2);
if (args[0] === "--version") { console.log("2.1.400 (Claude Code)"); process.exit(0); }
if (args[0] === "auth") process.exit(fs.existsSync(path.join(process.env.HOME, ".claude", ".credentials.json")) ? 0 : 1);
const prompt = fs.readFileSync(0, "utf8");
let result;
if (prompt.includes("You are the planner")) {
  result = { risk: "L0", maxParallel: 1, summary: "Add a short project overview to README.md", steps: [{ key: "readme", title: "Add the overview", repository: "${REPOSITORY}", role: "implementer", scope: ["README.md"], dependsOn: [], capabilities: [] }] };
} else if (prompt.includes("You are the reviewer")) {
  result = { verdict: "approve", summary: "The overview is correct.", findings: [] };
} else {
  fs.appendFileSync("README.md", "\\n## Project overview\\n\\nA shop.\\n");
  result = { summary: "Added the overview.", articles: [], openQuestions: [] };
}
const session = "00000000-0000-4000-8000-000000000001";
console.log(JSON.stringify({ type: "system", subtype: "init", session_id: session, model: "fake", claude_code_version: "2.1.400" }));
console.log(JSON.stringify({ type: "result", subtype: "success", is_error: false, session_id: session, result: JSON.stringify(result), num_turns: 1, duration_ms: 10, total_cost_usd: 0, usage: { input_tokens: 1, output_tokens: 1 } }));
`;

/** A person's machine: a home of its own, Claude Code that is not signed in, and the runner once it is installed. */
export class Machine {
  private daemon?: ChildProcess;
  private readonly env: NodeJS.ProcessEnv;

  constructor(private readonly dir: string, github: FakeGitHub) {
    const tools = path.join(dir, "bin");
    mkdirSync(tools, { recursive: true });
    const script = (name: string, text: string) => {
      writeFileSync(path.join(tools, name), text);
      chmodSync(path.join(tools, name), 0o755);
    };
    script("claude", CLAUDE);
    // The runner gives git a clean environment; the way to the fake GitHub is put back here.
    const git = execFileSync("which", ["git"]).toString().trim();
    script("git", `#!/bin/sh\nexport https_proxy=${github.proxy} GIT_SSL_CAINFO=${github.certificate}\nexec ${git} "$@"\n`);
    this.env = { HOME: dir, PATH: `${tools}:${path.dirname(process.execPath)}:/usr/bin:/bin`, HTTPS_PROXY: github.proxy, SSL_CERT_FILE: github.certificate };
  }

  /** What install.sh does with the command and the token of the panel; answers with the machine's own fingerprint. */
  install(server: string, token: string): string {
    const file = path.join(this.dir, "token");
    writeFileSync(file, token, { mode: 0o600 });
    const data = path.join(this.dir, "data");
    execFileSync(bin("ai-runner"), ["enroll", "--server", server, "--data-dir", data, "--token-file", file], { env: this.env, stdio: "ignore" });
    this.daemon = spawn(bin("ai-runner"), ["run", "--data-dir", data, "--cli-home", this.dir, "--workspace-min-free-mib", "1"], { env: this.env, stdio: ["ignore", "ignore", process.env.FIRST_RUN_LOG ? "inherit" : "ignore"] });
    return /SHA256:\S+/.exec(execFileSync(bin("ai-runner"), ["fingerprint", "--data-dir", data], { env: this.env }).toString())![0];
  }

  /** "claude setup-token" and what follows it. */
  signIn() {
    mkdirSync(path.join(this.dir, ".claude"), { recursive: true });
    writeFileSync(path.join(this.dir, ".claude", ".credentials.json"), "{}", { mode: 0o600 });
  }

  async stop() {
    await stopped(this.daemon);
  }
}

async function stopped(child?: ChildProcess) {
  if (!child || child.exitCode !== null) return;
  const gone = new Promise((r) => child.once("exit", r));
  child.kill("SIGTERM");
  await gone;
}

/** A panel with nothing in it, as right after its installation. */
export class EmptyPanel {
  url = "";
  private server?: ChildProcess;

  constructor(private readonly dir: string, private readonly github: FakeGitHub) {}

  async start() {
    // A free port of the system's choice, held until just before the panel takes it.
    const probe = http.createServer();
    const port = await listen(probe);
    await new Promise((r) => probe.close(r));
    this.url = `http://localhost:${port}`;
    this.server = spawn(bin("ai-platform"), ["serve", "--addr", `127.0.0.1:${port}`, "--data-dir", this.dir], {
      env: { PATH: process.env.PATH, HOME: path.dirname(this.dir), HTTPS_PROXY: this.github.proxy, SSL_CERT_FILE: this.github.certificate },
      stdio: ["ignore", "ignore", process.env.FIRST_RUN_LOG ? "inherit" : "ignore"],
    });
    for (let i = 0; i < 150; i++) {
      if ((await fetch(`${this.url}/api/health`).catch(() => undefined))?.ok) return;
      await new Promise((r) => setTimeout(r, 200));
    }
    throw new Error("the panel did not start (FIRST_RUN_LOG=1 shows its log)");
  }

  setupToken() {
    const file = path.join(this.dir, "secrets", "setup-token");
    return existsSync(file) ? readFileSync(file, "utf8").trim() : execFileSync(bin("ai-platform"), ["setup-token", "--data-dir", this.dir]).toString().trim();
  }

  async stop() {
    await stopped(this.server);
  }
}

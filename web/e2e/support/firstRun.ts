import { execFileSync, spawn, type ChildProcess } from "node:child_process";
import { createHash, generateKeyPairSync, randomUUID } from "node:crypto";
import { chmodSync, existsSync, mkdirSync, readFileSync, readdirSync, renameSync, symlinkSync, writeFileSync } from "node:fs";
import http, { type IncomingMessage, type ServerResponse } from "node:http";
import https from "node:https";
import { connect, type AddressInfo } from "node:net";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { runCgi } from "./cgi";

// KIN-282, KIN-328: the world around an empty panel, for e2e/first-run.flow.ts and e2e/several-repositories.flow.ts: GitHub (its API, its web page for a new App and its
// git server) and a machine with a Claude Code. Panel and runner are the real binaries; they reach the fake GitHub through
// a proxy that knows nothing else, so the test never leaves this machine.

const repo = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..", "..", "..");
const bin = (name: string) => path.join(repo, "bin", name);
/** GitHub's answers where a kind fake would say 200, word for word: the one table the Go client is tested against too (KIN-362). */
const realAnswers = JSON.parse(readFileSync(path.join(repo, "internal/integrations/adapters/github/testdata/github-answers.json"), "utf8")) as { name: string; status: number; body: unknown }[];
const real = (name: string) => {
  const found = realAnswers.find((a) => a.name === name);
  if (!found) throw new Error(`no answer "${name}" in github-answers.json`);
  return found;
};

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

export interface Pull {
  repository: string;
  number: number;
  title: string;
  body: string;
  html_url: string;
  state: string;
  merged: boolean;
  merge_commit_sha?: string;
  head: { ref: string; sha: string };
  base: { ref: string };
}

/** What GitHub adds to every repository it lists, about 5 KiB each: a fake with tiny objects hid that a real page was cut (KIN-347). */
function realSize(full: string) {
  const urls = ("archive assignees blobs branches collaborators comments commits compare contents contributors deployments downloads events forks git_commits git_refs git_tags hooks " +
    "issue_comment issue_events issues keys labels languages merges milestones notifications pulls releases stargazers statuses subscribers subscription tags teams trees").split(" ");
  return {
    ...Object.fromEntries(urls.map((u) => [`${u}_url`, `https://api.github.com/repos/${full}/${u}{/parameter}`])),
    topics: ["payments", "typescript", "microservice", "event-driven", "postgresql", "kubernetes"],
    permissions: { admin: false, maintain: false, push: false, triage: false, pull: false },
    license: { key: "apache-2.0", name: "Apache License 2.0", spdx_id: "Apache-2.0", url: "https://api.github.com/licenses/apache-2.0" },
    custom_properties: Object.fromEntries(Array.from({ length: 12 }, (_, i) => [`property-${i}`, "a value of the organisation"])),
  };
}

interface FakeRepository {
  name: string;
  description?: string;
  /** Nobody has committed anything yet. */
  empty?: boolean;
  /** The name it had before: GitHub still knows it and redirects. */
  was?: string;
}

/** Every repository is private, of a Free plan, and its master was renamed to main once: the kindest case is not the common one. */
export class FakeGitHub {
  /** The App is created on GitHub; it is installed on the repository once the Owner does so. */
  installed = false;
  /** Everything that was written, as "METHOD /path base-or-ref". */
  readonly writes: string[] = [];
  readonly pulls: Pull[] = [];
  /** What CI says about a commit of a repository; undefined: the repository has no CI. */
  ci: (repository: string, sha: string) => "success" | "failure" | "in_progress" | undefined = () => undefined;
  /** Repositories whose next merges GitHub refuses. */
  readonly refuseMerge = new Set<string>();
  /** Git requests GitHub let in: what the token allows for the contents of the repository it was made for. */
  readonly gitUses: { repository: string; service: "fetch" | "push"; contents: string }[] = [];
  /** Git requests it refused: no token, or one that does not cover the repository or the push. */
  readonly gitRefusals: string[] = [];
  /** Repositories whose git server does not answer. */
  readonly unavailable = new Set<string>();
  private readonly tokens = new Map<string, { repositories: string[]; contents: string }>();
  /** Merges in their order, as "owner/name#1". */
  readonly merges: string[] = [];
  readonly certificate: string;
  proxy = "";
  private readonly servers: (http.Server | https.Server)[] = [];
  private readonly pem = generateKeyPairSync("rsa", { modulusLength: 2048, publicKeyEncoding: { type: "spki", format: "pem" }, privateKeyEncoding: { type: "pkcs1", format: "pem" } }).privateKey;

  /** The private key of the App, for a test that connects it by hand. */
  get appKey() {
    return this.pem;
  }

  constructor(private readonly dir: string, private readonly repositories: FakeRepository[] = [{ name: REPOSITORY }]) {
    mkdirSync(dir, { recursive: true });
    this.certificate = path.join(dir, "cert.pem");
    execFileSync("openssl", ["req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "2", "-subj", "/CN=fake-github", "-keyout", path.join(dir, "key.pem"), "-out", this.certificate,
      "-addext", "subjectAltName=DNS:api.github.com,DNS:github.com,DNS:api.ipify.org,DNS:api6.ipify.org,DNS:api64.ipify.org"], { stdio: "ignore" });
    for (const { name, empty } of repositories) {
      if (empty) {
        execFileSync("git", ["init", "--bare", "-b", "main", this.bare(name)], { stdio: "ignore" });
        continue;
      }
      const work = path.join(dir, "work", name);
      mkdirSync(work, { recursive: true });
      const git = (...args: string[]) =>
        execFileSync("git", ["-c", "user.name=Maria", "-c", "user.email=maria@example.com", "-C", work, ...args], { stdio: "ignore", env: { ...process.env, GIT_CONFIG_GLOBAL: "/dev/null" } });
      git("init", "-b", "main");
      writeFileSync(path.join(work, "README.md"), name === REPOSITORY ? "# Online shop\n" : `# ${name}\n`);
      git("add", ".");
      git("commit", "-m", "First commit");
      execFileSync("git", ["clone", "--bare", work, this.bare(name)], { stdio: "ignore" });
      this.inBare(name, "config", "http.receivepack", "true");
    }
  }

  private bare(repository: string) {
    return path.join(this.dir, "git", `${repository}.git`);
  }

  private inBare(repository: string, ...args: string[]) {
    return execFileSync("git", ["-C", this.bare(repository), "-c", "user.name=GitHub", "-c", "user.email=noreply@github.com", ...args], { stdio: ["ignore", "pipe", "ignore"] }).toString().trim();
  }

  /** Files that are on main before anything starts; a value of { link } is a symbolic link. */
  seed(repository: string, files: Record<string, string | { link: string }>) {
    const work = path.join(this.dir, "work", repository);
    for (const [name, content] of Object.entries(files)) {
      mkdirSync(path.dirname(path.join(work, name)), { recursive: true });
      if (typeof content === "string") writeFileSync(path.join(work, name), content);
      else symlinkSync(content.link, path.join(work, name));
    }
    const git = (...args: string[]) =>
      execFileSync("git", ["-c", "user.name=Maria", "-c", "user.email=maria@example.com", "-C", work, ...args], { stdio: "ignore", env: { ...process.env, GIT_CONFIG_GLOBAL: "/dev/null" } });
    git("add", "-A", "-f");
    git("commit", "-m", "More files");
    git("push", this.bare(repository), "main");
  }

  /** Every branch and what it points to. */
  refs(repository = REPOSITORY) {
    return this.inBare(repository, "for-each-ref", "--format=%(refname) %(objectname)");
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

  /** The commit a branch points to now; "" when there is none. */
  head(branch: string, repository = REPOSITORY) {
    try {
      return this.inBare(repository, "rev-parse", "--verify", `refs/heads/${branch}`);
    } catch {
      return "";
    }
  }

  /** "Rename repository" on GitHub: the old name answers with a redirect from now on. */
  rename(from: string, to: string) {
    renameSync(this.bare(from), this.bare(to));
    Object.assign(this.repositories.find((r) => r.name === from)!, { name: to, was: from });
  }

  /** What "New branch" on GitHub does. */
  createBranch(name: string, repository = REPOSITORY) {
    this.inBare(repository, "branch", name, "main");
  }

  /** The file as it is on a branch or at a commit. */
  read(at: string, file: string, repository = REPOSITORY) {
    return execFileSync("git", ["-C", this.bare(repository), "show", `${at}:${file}`], { stdio: ["ignore", "pipe", "inherit"] }).toString();
  }

  /** The names of the files on a branch. */
  files(branch: string, repository = REPOSITORY) {
    return this.inBare(repository, "ls-tree", "-r", "--name-only", branch).split("\n");
  }

  /** "Merge pull request" on GitHub, by the platform or by a person: a real merge commit on the base branch. */
  merge(pull: Pull) {
    const [base, head] = [this.head(pull.base.ref, pull.repository), this.head(pull.head.ref, pull.repository)];
    const tree = this.inBare(pull.repository, "merge-tree", "--write-tree", base, head).split("\n")[0]!;
    const commit = this.inBare(pull.repository, "commit-tree", tree, "-p", base, "-p", head, "-m", `Merge pull request #${pull.number}`);
    this.inBare(pull.repository, "update-ref", `refs/heads/${pull.base.ref}`, commit, base);
    Object.assign(pull, { state: "closed", merged: true, merge_commit_sha: commit });
    this.merges.push(`${pull.repository}#${pull.number}`);
    return commit;
  }

  private async api(req: IncomingMessage, res: ServerResponse) {
    const url = new URL(req.url!, "https://api.github.com");
    const raw = (await bodyOf(req)).toString();
    const body = (raw ? JSON.parse(raw) : {}) as Record<string, string>;
    const reply = (status: number, json: unknown) => void res.writeHead(status, { "Content-Type": "application/json" }).end(JSON.stringify(json));
    const answer = (name: string) => reply(real(name).status, real(name).body);
    const moved = (status: number, to: string) => {
      res.setHeader("Location", to);
      return reply(status, { message: "Moved Permanently", url: to, documentation_url: "https://docs.github.com/rest/guides/best-practices-for-using-the-rest-api#follow-redirects" });
    };
    let at = url.pathname;
    for (const [i, { name, was }] of this.repositories.entries()) {
      const byId = `/repositories/${i + 1}`;
      // Every path below an old name leads to the repository's id, and everything below the id is served.
      if (was && (at === `/repos/${was}` || at.startsWith(`/repos/${was}/`))) return moved(req.method === "GET" ? 301 : 307, `https://api.github.com${byId}${at.slice(`/repos/${was}`.length)}${url.search}`);
      if (at.startsWith(`${byId}/`)) at = `/repos/${name}${at.slice(byId.length)}`;
    }
    const route = `${req.method} ${at}`;
    const listed = this.repositories.map(({ name, description = "" }, i) => ({
      ...realSize(name), id: i + 1, name: name.split("/")[1]!, full_name: name, description, owner: { login: name.split("/")[0]! }, private: true, archived: false, default_branch: "main",
    }));
    // The repository the request is about.
    const repository = listed.find((r) => at === `/repos/${r.full_name}` || at.startsWith(`/repos/${r.full_name}/`) || at === `/repositories/${r.id}`);
    if (req.method !== "GET" && !at.endsWith("/access_tokens")) this.writes.push(`${route} ${body.base ?? body.ref ?? ""}`.trim());
    if (/^POST \/app-manifests\/[^/]+\/conversions$/.test(route)) return reply(201, { id: 4242, slug: "kindevai-first-run", pem: this.pem, webhook_secret: null });
    if (route === "GET /app") return reply(200, { slug: "kindevai-first-run" });
    if (route === "GET /app/installations") {
      const permissions = { contents: "write", pull_requests: "write", checks: "read", metadata: "read", administration: "write" };
      return reply(200, this.installed ? [{ id: 7, account: { login: "acme" }, html_url: "https://github.com/settings/installations/7", suspended_at: null, permissions }] : []);
    }
    if (route === "POST /app/installations/7/access_tokens") {
      const token = `ghs_${createHash("sha256").update(randomUUID()).digest("hex").slice(0, 36)}`;
      const asked = body as unknown as { repositories?: string[]; permissions?: { contents?: string; statuses?: string } };
      // An App installed before KIN-436 has no "statuses: read": GitHub refuses such a token, word for word.
      if (asked.permissions?.statuses) return reply(422, { message: "The permissions requested are not granted to this installation." });
      if ((asked.repositories ?? []).some((r) => !listed.some((l) => l.name === r)))
        return reply(422, { message: "There is at least one repository that does not exist or is not accessible to the parent installation." });
      this.tokens.set(token, { repositories: (asked.repositories ?? []).map((r) => `acme/${r}`), contents: asked.permissions?.contents ?? "none" });
      return reply(201, { token, expires_at: new Date(Date.now() + 3_600_000).toISOString() });
    }
    if (route === "GET /installation/repositories") return reply(200, { total_count: listed.length, repositories: listed });
    if (!repository) return reply(404, { message: "Not Found" });
    const name = repository.full_name;
    const own = `/repos/${name}`;
    if (route === `GET ${own}/installation`) return this.installed ? reply(200, { id: 7 }) : reply(404, { message: "Not Found" });
    if (route === `GET ${own}` || route === `GET /repositories/${repository.id}`) return reply(200, repository);
    if (at === `${own}/branches/master` && !this.head("master", name) && this.head("main", name)) return moved(301, `https://api.github.com${own}/branches/main`);
    if (at.startsWith(`${own}/branches/`)) return this.head(decodeURIComponent(at.slice(`${own}/branches/`.length)), name) ? reply(200, { protected: false }) : reply(404, { message: "Branch not found" });
    // A private repository on a Free plan has no branch rules (KIN-319): GitHub's answer, word for word.
    if (at.startsWith(`${own}/rules/branches/`)) return answer("free-plan-rules");
    if (at.startsWith(`${own}/git/ref/heads/`)) {
      if (!this.refs(name)) return answer("empty-repository");
      const sha = this.head(decodeURIComponent(at.slice(`${own}/git/ref/heads/`.length)), name);
      return sha ? reply(200, { object: { type: "commit", sha } }) : reply(404, { message: "Not Found" });
    }
    if (route === `POST ${own}/git/refs`) {
      const branch = body.ref!.replace(/^refs\/heads\//, "");
      if (this.head(branch, name)) return reply(422, { message: "Reference already exists" });
      this.inBare(name, "branch", branch, body.sha!);
      return reply(201, { ref: body.ref });
    }
    if (at.endsWith("/check-runs")) {
      const ref = decodeURIComponent(at.slice(`${own}/commits/`.length, -"/check-runs".length));
      const state = this.ci(name, this.head(ref, name) || ref);
      const run = state && { id: 1, name: "test", status: state === "in_progress" ? state : "completed", conclusion: state === "in_progress" ? null : state, output: { title: state, summary: "" } };
      return reply(200, { total_count: run ? 1 : 0, check_runs: run ? [run] : [] });
    }
    const pulls = this.pulls.filter((p) => p.repository === name).map((p) => (p.merged ? p : Object.assign(p, { head: { ref: p.head.ref, sha: this.head(p.head.ref, name) } })));
    if (route === `GET ${own}/pulls`) return reply(200, pulls.filter((p) => p.state === "open" && p.base.ref === url.searchParams.get("base") && url.searchParams.get("head") === `acme:${p.head.ref}`));
    if (route === `POST ${own}/pulls`) {
      const number = pulls.length + 1;
      const pull: Pull = { repository: name, number, title: body.title!, body: body.body ?? "", html_url: `https://github.com/${name}/pull/${number}`, state: "open", merged: false,
        head: { ref: body.head!, sha: this.head(body.head!, name) }, base: { ref: body.base! } };
      this.pulls.push(pull);
      return reply(201, pull);
    }
    const pull = pulls.find((p) => at === `${own}/pulls/${p.number}` || at === `${own}/pulls/${p.number}/merge`);
    if (!pull) return reply(404, { message: "Not Found" });
    if (req.method === "PUT") {
      if (this.refuseMerge.has(name) || pull.state !== "open") return reply(405, { message: "Pull Request is not mergeable" });
      if (body.sha !== pull.head.sha) return reply(409, { message: "Head branch was modified. Review and try the merge again." });
      return reply(200, { sha: this.merge(pull), merged: true });
    }
    if (req.method === "PATCH") pull.body = body.body ?? pull.body;
    return reply(200, { ...pull, mergeable_state: "clean" });
  }

  /** Git's own server program, as a CGI script. */
  private async git(req: IncomingMessage, res: ServerResponse) {
    const url = new URL(req.url!, "https://github.com");
    const raw = await bodyOf(req);
    const old = this.repositories.find((r) => r.was && url.pathname.startsWith(`/${r.was}.git/`));
    if (old) return void res.writeHead(301, { Location: `https://github.com/${old.name}${url.pathname.slice(old.was!.length + 1)}${url.search}` }).end();
    // Every repository is private: a token made for it, which may write its contents for a push.
    const asked = /^\/([\w.-]+\/[\w.-]+)\.git\//.exec(url.pathname)?.[1] ?? "";
    const service = url.pathname.endsWith("/git-receive-pack") || url.searchParams.get("service") === "git-receive-pack" ? "push" : "fetch";
    const token = Buffer.from((req.headers.authorization ?? "").replace(/^Basic /, ""), "base64").toString().split(":")[1] ?? "";
    const grant = this.tokens.get(token);
    const allowed = grant?.repositories.includes(asked) && (grant.contents === "write" || (service === "fetch" && grant.contents === "read"));
    if (!grant || !allowed) {
      this.gitRefusals.push(`${service} ${asked} ${grant ? `with a token for ${grant.repositories.join()} (contents: ${grant.contents})` : "without a token"}`);
      return void res.writeHead(grant ? 403 : 401, grant ? {} : { "WWW-Authenticate": 'Basic realm="GitHub"' }).end();
    }
    if (this.unavailable.has(asked)) return void res.writeHead(503).end();
    this.gitUses.push({ repository: asked, service, contents: grant.contents });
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

/** The sample task of the setup guide: sets `result` from the prompt. */
const SAMPLE = `
if (prompt.includes("You are the planner")) {
  result = { risk: "L0", maxParallel: 1, summary: "Add a short project overview to README.md", steps: [{ key: "readme", title: "Add the overview", repository: "${REPOSITORY}", role: "implementer", scope: ["README.md"], dependsOn: [], capabilities: [] }] };
} else if (prompt.includes("You are the reviewer")) {
  result = { verdict: "approve", summary: "The overview is correct.", findings: [] };
} else {
  fs.appendFileSync("README.md", "\\n## Project overview\\n\\nA shop.\\n");
  result = { summary: "Added the overview.", articles: [], openQuestions: [] };
}`;

/**
 * Claude Code as the runner uses it: its version, whether it is signed in, and the roles of a task as `answers` plays them
 * (JavaScript that sees \`prompt\` and sets \`result\`). Every prompt is kept for the test in ~/prompts.
 */
const claude = (answers: string) => `#!${process.execPath}
const fs = require("node:fs");
const path = require("node:path");
const args = process.argv.slice(2);
if (args[0] === "--version") { console.log("2.1.400 (Claude Code)"); process.exit(0); }
if (args[0] === "auth") process.exit(fs.existsSync(path.join(process.env.HOME, ".claude", ".credentials.json")) ? 0 : 1);
const prompt = fs.readFileSync(0, "utf8");
let result;
const kept = path.join(process.env.HOME, "prompts");
fs.mkdirSync(kept, { recursive: true });
fs.writeFileSync(path.join(kept, String(fs.readdirSync(kept).length).padStart(3, "0") + ".txt"), "cwd " + fs.readdirSync(".").join(" ") + "\\n" + prompt);
${answers}
const session = "00000000-0000-4000-8000-000000000001";
console.log(JSON.stringify({ type: "system", subtype: "init", session_id: session, model: "fake", claude_code_version: "2.1.400" }));
console.log(JSON.stringify({ type: "result", subtype: "success", is_error: false, session_id: session, result: JSON.stringify(result), num_turns: 1, duration_ms: 10, total_cost_usd: 0, usage: { input_tokens: 1, output_tokens: 1 } }));
`;

/** A person's machine: a home of its own, Claude Code that is not signed in, and the runner once it is installed. */
export class Machine {
  private daemon?: ChildProcess;
  private readonly env: NodeJS.ProcessEnv;

  constructor(private readonly dir: string, github: FakeGitHub, answers = SAMPLE) {
    const tools = path.join(dir, "bin");
    mkdirSync(tools, { recursive: true });
    const script = (name: string, text: string) => {
      writeFileSync(path.join(tools, name), text);
      chmodSync(path.join(tools, name), 0o755);
    };
    script("claude", claude(answers));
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

  /** What the CLI was asked, in order; the first line names the files of its working directory. */
  prompts(): string[] {
    const dir = path.join(this.dir, "prompts");
    return existsSync(dir) ? readdirSync(dir).sort().map((f) => readFileSync(path.join(dir, f), "utf8")) : [];
  }

  /** What the fake CLI left in its home as JSON; undefined when it did not. */
  left<T>(name: string): T | undefined {
    const file = path.join(this.dir, name);
    return existsSync(file) ? (JSON.parse(readFileSync(file, "utf8")) as T) : undefined;
  }

  /** What the fake CLI left in its home as lines of JSON. */
  lines<T>(name: string): T[] {
    const file = path.join(this.dir, name);
    return existsSync(file) ? readFileSync(file, "utf8").trim().split("\n").map((l) => JSON.parse(l) as T) : [];
  }

  /** Copies of other repositories the runner has on its disk now, one directory per attempt. */
  copies(): string[] {
    const dir = path.join(this.dir, "data", "workspaces", ".reads");
    return existsSync(dir) ? readdirSync(dir) : [];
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

import { existsSync, readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { describe, expect, it } from "vitest";
import { SDK_INSTALL_CODES, SDK_NAMES, TOOL_ORIGINS } from "../features/sdkInstall/sdk";
import { en } from "../i18n/locales/en";
import { ru } from "../i18n/locales/ru";
import type { Blocker, BlockerSdk, DiscussionMessage, ProjectSdkInstall, RunnerCapabilities } from "./types";

// SDKs a machine finds and installs by itself: the wire model of the panel's API, as the Go views write it
// (runners/adapters/httpapi/storage.go: ToolView, CapabilitiesView; projects/adapters/httpapi/sdkinstall.go:
// SDKInstallView; tracker/adapters/httpapi/blockers.go: BlockerSDKView; workflow/app/sdkinstall.go: the details of the
// chat notices). The samples are typed with `satisfies`, so the typecheck fails when a field is missing, extra or of
// the wrong type. The closed lists (failure codes, tool origins, installable SDKs) are read from the Go sources, so a
// value added there fails here first. Change the Go view, types.ts and this file together.

const at = "2026-12-12T10:00:00Z";
const sha = "9f".repeat(32);

const capabilities = {
  os: "linux",
  arch: "amd64",
  wsl: false,
  strictEgress: true,
  tools: [
    { name: "git", version: "2.43.0", origin: "path" },
    { name: "go", version: "1.24.0", origin: "found" },
    { name: "node", version: "22.11.0", origin: "installed" },
    { name: "make", version: "4.3", origin: "" }, // a runner that does not say
  ],
  installable: ["npm"],
  reportedAt: at,
} satisfies RunnerCapabilities;

/** A runner from before the fields: no origin, no installable. */
const older = { os: "linux", arch: "amd64", wsl: false, strictEgress: false, tools: [{ name: "git", version: "2.43.0" }], reportedAt: at } satisfies RunnerCapabilities;

const byDefault = { enabled: true, decided: false, setBy: "", setAt: null } satisfies ProjectSdkInstall;
const turnedOff = { enabled: false, decided: true, setBy: "owner", setAt: at } satisfies ProjectSdkInstall;

const sdk = { name: "go", version: "1.24.0", code: "verification" } satisfies BlockerSdk;
const unnamed = { name: "", version: "", code: "internal" } satisfies BlockerSdk;

const blocker = {
  id: "t9/api",
  kind: "sdk_install_failed",
  projectId: "p1",
  projectName: "Alpha",
  title: "Build the API",
  taskId: "t9",
  since: at,
  who: { kind: "owner" },
  action: "fix_sdk_install",
  where: { href: "/runners/r7" },
  runnerId: "r7",
  impact: 1,
  actionable: true,
  mine: true,
  sdk,
} satisfies Blocker;

const message = { id: "m1", role: "system", author: "system", planRevision: 1, text: "Runner r7 installed go 1.24.0 …", status: "ANSWERED", createdAt: at, updatedAt: at } as const;
const installed = {
  ...message,
  notice: "sdk_installed",
  details: { sdk: "go", version: "1.24.0", source: "go.dev", sha256: sha, runner: "r7", step: "api" },
} satisfies DiscussionMessage;
const failed = {
  ...message,
  notice: "sdk_install_failed",
  details: { sdk: "node", version: "", code: "download", runner: "r7", step: "web" },
} satisfies DiscussionMessage;

const internalDir = join(dirname(fileURLToPath(import.meta.url)), "../../../internal");
const go = (file: string) => readFileSync(join(internalDir, file), "utf8");
const sorted = (xs: readonly string[]) => [...xs].sort();
// The Go side lands with the other parts of the same task, each on its own: a checkout without a file has nothing to
// compare with yet, and the check starts by itself once the file is there.
const without = (file: string) => !existsSync(join(internalDir, file));

describe("SDK install wire model", () => {
  it("types what the API sends", () => {
    expect(capabilities.tools.map((x) => x.origin)).toEqual(["path", "found", "installed", ""]);
    expect(older.tools[0]).not.toHaveProperty("origin");
    expect([byDefault.decided, turnedOff.enabled]).toEqual([false, false]);
    expect([blocker.sdk.code, unnamed.name]).toEqual(["verification", ""]);
    expect(Object.keys(installed.details)).toEqual(["sdk", "version", "source", "sha256", "runner", "step"]);
    expect(Object.keys(failed.details)).toEqual(["sdk", "version", "code", "runner", "step"]);
  });

  it.skipIf(without("workflow/domain/sdkinstall.go"))("knows every failure code the Control Plane explains to the Owner", () => {
    // SDKInstallAction: one case per code of the protocol, and the fall-through for internal.
    const body = /func SDKInstallAction\(code string\) string \{\n([\s\S]*?)\n\}\n/.exec(go("workflow/domain/sdkinstall.go"))?.[1] ?? "";
    const codes = [...body.matchAll(/\bcase "([a-z_]+)":/g)].map((m) => m[1]!);
    expect(codes.length).toBeGreaterThan(10);
    expect(sorted(SDK_INSTALL_CODES)).toEqual(sorted([...codes, "internal"]));
  });

  it.skipIf(without("protocol/sdk.go"))("knows every origin of a tool and every SDK a machine installs", () => {
    const src = go("protocol/sdk.go");
    const origins = [...src.matchAll(/\bToolOrigin[A-Z]\w*\s*=\s*"([a-z]+)"/g)].map((m) => m[1]!);
    expect(sorted(TOOL_ORIGINS)).toEqual(sorted(origins));
    const sdks = [...src.matchAll(/\bSDK(Go|Node)\s*=\s*"([a-z]+)"/g)].map((m) => m[2]!);
    expect(sorted(Object.keys(SDK_NAMES))).toEqual(sorted(sdks));
  });

  it.each([
    ["en", en],
    ["ru", ru],
  ])("words every code and origin in %s", (_lng, c) => {
    const words = c.sdkInstall as Record<string, string>;
    expect(SDK_INSTALL_CODES.filter((x) => !words[`fix_${x}`])).toEqual([]);
    const runners = c.runners as Record<string, string>;
    expect(TOOL_ORIGINS.filter((x) => x !== "path" && !runners[`toolOrigin_${x}`])).toEqual([]);
  });
});

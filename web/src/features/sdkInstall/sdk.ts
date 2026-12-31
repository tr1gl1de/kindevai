import type { TFunction } from "i18next";
import type { SdkInstallCode, ToolOrigin } from "../../api/types";

// SDKs a machine finds beside the program's PATH and installs by itself (Go, Node.js): the closed lists of the API
// and their words. Everything shown comes from these lists: a name, a version or a code the panel does not know is
// never printed as a runner or the server wrote it. api/sdk.contract.test.ts compares the lists with the Go sources.

/** Why an install failed (protocol.SDKInstallCodes). */
export const SDK_INSTALL_CODES = [
  "disabled", "platform", "version", "source", "network_profile", "proxy", "download", "verification", "package", "no_space",
  "directory", "does_not_run", "interrupted", "timeout", "internal",
] as const satisfies readonly SdkInstallCode[];

/** Where a machine got a tool. */
export const TOOL_ORIGINS = ["path", "found", "installed"] as const satisfies readonly ToolOrigin[];

/** The SDKs a machine installs, as people call them. */
export const SDK_NAMES: Readonly<Record<string, string>> = { go: "Go", node: "Node.js" };

const VERSION = /^\d{1,5}\.\d{1,5}\.\d{1,5}$/;

/** "Go 1.24.0", "Node.js", or "an SDK" for a name outside the list (its version is then left out too). */
export function sdkLabel(t: TFunction, name: string, version = ""): string {
  if (!Object.hasOwn(SDK_NAMES, name)) return t("sdkInstall.unnamed");
  return VERSION.test(version) ? `${SDK_NAMES[name]} ${version}` : SDK_NAMES[name]!;
}

/** What stopped the install and what the Owner does about it; an unknown code reads as internal. */
export function sdkFix(t: TFunction, code: string): string {
  const known = SDK_INSTALL_CODES.find((c) => c === code) ?? "internal";
  return t(`sdkInstall.fix_${known}`);
}

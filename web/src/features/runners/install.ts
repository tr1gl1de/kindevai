import type { RunnerInstall } from "../../api/types";

// KIN-266: the ready install command of "Add runner". The enrollment token is never part of it: install.sh refuses it
// as an argument (shell history, process list) and asks for it on the terminal. Every flag used here is checked
// against install.sh in internal/runners/app/install_test.go.

const INSTALLER = "https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh";
const DOCS = "https://tr1gl1de.github.io/kindevai";

export const platforms = ["linux", "wsl", "macos"] as const;
export type Platform = (typeof platforms)[number];

export interface InstallOptions {
  platform: Platform;
  /** A system service with its own user (sudo) instead of the current user's. */
  system: boolean;
  /** Also run GitHub Actions runners (--ci-workloads); implies the system service. */
  ci: boolean;
}

export const defaultInstallOptions: InstallOptions = { platform: "linux", system: false, ci: false };

/** The address the runner connects to: the configured public URL, else the one this browser uses. */
export const serverAddress = (install: RunnerInstall, origin = window.location.origin) => install.server || origin;

/** CI workloads as they apply: Linux only, and only when the installed release's installer knows the flag. */
export const ciApplies = (install: RunnerInstall, o: InstallOptions) => o.ci && install.ciWorkloads && o.platform !== "macos";

const quote = (s: string) => (/^[\w.:/-]+$/.test(s) ? s : `'${s.replaceAll("'", `'\\''`)}'`);

export function installCommand(install: RunnerInstall, o: InstallOptions, origin?: string): string {
  const ci = ciApplies(install, o);
  const sudo = o.platform !== "macos" && (o.system || ci);
  return [
    `curl -fsSL ${INSTALLER} | ${sudo ? "sudo " : ""}sh -s -- runner --server ${quote(serverAddress(install, origin))}`,
    install.version && `--version ${quote(install.version)}`,
    ci && "--ci-workloads",
  ]
    .filter(Boolean)
    .join(" ");
}

/** loopback: only this very machine reaches it; insecure: plain HTTP to another host, which the runner refuses. */
export function addressReach(address: string): "ok" | "loopback" | "insecure" {
  const u = new URL(address);
  if (u.hostname === "localhost" || u.hostname === "[::1]" || /^127(\.\d+){3}$/.test(u.hostname)) return "loopback";
  return u.protocol === "https:" ? "ok" : "insecure";
}

/** A page of the docs site in the reader's language, e.g. "troubleshooting/#machine". */
export const docsUrl = (lang: string, page: string) => `${DOCS}/${lang.startsWith("ru") ? "ru/" : ""}${page}`;

/** What to do when the runner's service does not find an installed CLI (docs site, "Runners"). */
export const cliPathDocsUrl = (lang: string) => docsUrl(lang, "runners-reference/#cli-path");

/** How to set the public URL (docs site, "Start the Control Plane"). */
export const installDocsUrl = (lang: string) => docsUrl(lang, "installation/#start");

/** What to check when a machine does not connect (docs site, "Troubleshooting"). */
export const machineDocsUrl = (lang: string) => docsUrl(lang, "troubleshooting/#machine");

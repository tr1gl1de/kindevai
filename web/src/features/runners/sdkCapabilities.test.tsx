// A machine finds SDKs beside the program's PATH and installs a missing Go or Node.js by itself: its card says where
// each tool comes from and which ones it would install.
import { screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { Runner, RunnerCapabilities } from "../../api/types";
import { expectAccessible, renderWithI18n } from "../../test/render";
import { CapabilitiesSection } from "./Capabilities";

const at = "2026-12-12T10:00:00Z";
const caps = (c: Partial<RunnerCapabilities>): RunnerCapabilities =>
  ({ os: "linux", arch: "amd64", wsl: false, strictEgress: false, tools: [], terminal: false, reportedAt: at, ...c });
const runner = (c: RunnerCapabilities) => ({ id: "r1", capabilities: c }) as Runner;

/** The value beside a tool's name. */
function valueOf(name: string): HTMLElement {
  const term = screen.getAllByRole("term").find((x) => x.textContent === name);
  if (!term) throw new Error(`no row for ${name}`);
  return within(term.parentElement!).getByRole("definition");
}
const rows = () => screen.getAllByRole("term").map((x) => x.textContent);

const sdks = caps({
  tools: [
    { name: "git", version: "2.43.0", origin: "path" },
    { name: "go", version: "1.24.0", origin: "found" },
    { name: "make", version: "", origin: "found" },
    { name: "node", version: "22.11.0", origin: "installed" },
  ],
  installable: ["npm"],
});

describe("SDKs on a machine's card", () => {
  it.each([
    ["en", "1.24.0 — found outside the program's PATH", "Found, version unknown — found outside the program's PATH", "22.11.0 — installed by Kindevai",
      "Not on the machine: it installs it by itself when a step needs it"],
    ["ru", "1.24.0 — найден вне PATH программы", "Найден, версия неизвестна — найден вне PATH программы", "22.11.0 — установлен Kindevai",
      "На машине нет: она поставит сама, когда понадобится шагу"],
  ] as const)("shows what was found, installed and would be installed in %s", async (lng, found, unknown, installed, installable) => {
    const { container } = await renderWithI18n(<CapabilitiesSection runner={runner(sdks)} />, lng);
    expect(valueOf("go")).toHaveTextContent(found);
    expect(valueOf("make")).toHaveTextContent(unknown);
    expect(valueOf("node")).toHaveTextContent(installed);
    expect(valueOf("npm")).toHaveTextContent(installable);
    expect(valueOf("git")).toHaveTextContent(/^2\.43\.0$/); // on PATH: nothing to add
    await expectAccessible(container);
  });

  it("lists each tool once: the known ones first, then the others by name", async () => {
    await renderWithI18n(<CapabilitiesSection runner={runner(sdks)} />);
    expect(rows().filter((x) => ["claude", "codex", "git", "docker", "go", "make", "node", "npm"].includes(x ?? "")))
      .toEqual(["claude", "codex", "git", "docker", "go", "make", "node", "npm"]);
    expect(valueOf("docker")).toHaveTextContent("Not found");
  });

  it("reads a machine from before the fields as it did", async () => {
    await renderWithI18n(<CapabilitiesSection runner={runner(caps({ tools: [{ name: "go", version: "1.22.1" }, { name: "git", version: "2.43.0", origin: "" }] }))} />);
    expect(valueOf("go")).toHaveTextContent(/^1\.22\.1$/);
    expect(valueOf("git")).toHaveTextContent(/^2\.43\.0$/);
    expect(rows()).not.toContain("npm");
  });

  it("does not repeat a tool the machine both has and offers to install, and shows names as text", async () => {
    const odd = caps({ tools: [{ name: "go", version: "1.24.0", origin: "path" }], installable: ["go", "<b>x</b>"] });
    await renderWithI18n(<CapabilitiesSection runner={runner(odd)} />);
    expect(rows().filter((x) => x === "go")).toHaveLength(1);
    expect(valueOf("go")).toHaveTextContent(/^1\.24\.0$/);
    expect(valueOf("<b>x</b>")).toBeInTheDocument();
  });
});

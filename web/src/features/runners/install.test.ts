// KIN-266: the install command shown by "Add runner" and what is said about the address in it.
import { describe, expect, it } from "vitest";
import { addressReach, defaultInstallOptions, installCommand, installDocsUrl } from "./install";

const SCRIPT = "https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh";
const release = { server: "https://kindevai.example.com", version: "v1.4.0", ciWorkloads: true };
const dev = { server: "", version: "", ciWorkloads: false };

describe("installCommand", () => {
  it("fills in the public URL and pins the Control Plane's release", () => {
    expect(installCommand(release, defaultInstallOptions, "http://10.0.0.5:8080")).toBe(
      `curl -fsSL ${SCRIPT} | sh -s -- runner --server https://kindevai.example.com --version v1.4.0`,
    );
  });

  it("uses the browser's address without a public URL and pins nothing for a development build", () => {
    expect(installCommand(dev, defaultInstallOptions, "http://127.0.0.1:8080")).toBe(
      `curl -fsSL ${SCRIPT} | sh -s -- runner --server http://127.0.0.1:8080`,
    );
  });

  it("runs as root for the system service and for CI workloads, which need it", () => {
    expect(installCommand(release, { ...defaultInstallOptions, system: true })).toContain("| sudo sh -s -- runner --server");
    const ci = installCommand(release, { ...defaultInstallOptions, platform: "wsl", ci: true });
    expect(ci).toContain("| sudo sh -s -- runner");
    expect(ci).toMatch(/ --ci-workloads$/);
  });

  it("never uses sudo or CI workloads on macOS", () => {
    const c = installCommand(release, { platform: "macos", system: true, ci: true });
    expect(c).not.toContain("sudo");
    expect(c).not.toContain("--ci-workloads");
  });

  it("leaves out flags the installed release does not know", () => {
    expect(installCommand({ ...release, ciWorkloads: false }, { ...defaultInstallOptions, ci: true })).not.toContain("--ci-workloads");
  });

  it("quotes an address the shell would interpret", () => {
    expect(installCommand(dev, defaultInstallOptions, "http://[::1]:8080")).toContain("--server 'http://[::1]:8080'");
    expect(installCommand({ ...dev, server: "http://a$(id)'b" }, defaultInstallOptions)).toContain(`--server 'http://a$(id)'\\''b'`);
  });
});

describe("addressReach", () => {
  it.each([
    ["https://ai.example.com", "ok"],
    ["http://192.168.1.5:8080", "insecure"],
    ["http://127.example.com", "insecure"],
    ["http://localhost:8080", "loopback"],
    ["http://127.0.0.1:8080", "loopback"],
    ["http://127.0.1.1", "loopback"],
    ["http://[::1]:8080", "loopback"],
    ["https://localhost", "loopback"],
  ])("%s is %s", (url, want) => expect(addressReach(url)).toBe(want));
});

it("links to the installation page in the reader's language", () => {
  expect(installDocsUrl("en")).toBe("https://tr1gl1de.github.io/kindevai/installation/#start");
  expect(installDocsUrl("ru")).toBe("https://tr1gl1de.github.io/kindevai/ru/installation/#start");
});

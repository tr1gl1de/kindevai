import { render } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { CliText, Name, NameText } from "./CliText";

describe("CliText (KIN-181)", () => {
  it("sets each flag as one code element and leaves the rest as text", () => {
    const { container } = render(<p><CliText>{"run with --allow-terminal --max-parallel-steps 2 — or not"}</CliText></p>);
    expect(Array.from(container.querySelectorAll("code.cli-flag"), (c) => c.textContent)).toEqual([
      "--allow-terminal",
      "--max-parallel-steps",
    ]);
    expect(container.textContent).toBe("run with --allow-terminal --max-parallel-steps 2 — or not");
  });

  it("never takes a trailing hyphen into the flag", () => {
    const { container } = render(<p><CliText>{"--flag- next"}</CliText></p>);
    expect(container.querySelector("code.cli-flag")?.textContent).toBe("--flag");
  });

  it("sets a platform command with a hyphenated subcommand as one code element (KIN-187)", () => {
    const { container } = render(<p><CliText>{"Run ai-platform recover-owner on the server, or ai-runner alone."}</CliText></p>);
    // A bare binary name stays text: only the hyphenated subcommand would break at a hyphen.
    expect(Array.from(container.querySelectorAll("code.cli-flag"), (c) => c.textContent)).toEqual(["ai-platform recover-owner"]);
    expect(container.textContent).toBe("Run ai-platform recover-owner on the server, or ai-runner alone.");
  });
});

// KIN-186: hostnames, repositories and paths break only after a "/", never at their own hyphens.
describe("Name and NameText (KIN-186)", () => {
  const parts = (c: HTMLElement) => Array.from(c.querySelectorAll(".name-part"), (p) => p.textContent);

  it("splits a name into unbreakable parts after each slash", () => {
    const { container } = render(<p><Name>{"anna-macbook/workspaces"}</Name></p>);
    expect(parts(container)).toEqual(["anna-macbook/", "workspaces"]);
    expect(container.querySelectorAll("wbr")).toHaveLength(1);
    expect(container.textContent).toBe("anna-macbook/workspaces");
  });

  it("keeps a name without a slash in one part", () => {
    const { container } = render(<p><Name>{"build-01"}</Name></p>);
    expect(parts(container)).toEqual(["build-01"]);
  });

  it("finds the names inside a sentence and leaves the words alone", () => {
    const { container } = render(<p><NameText>{"Disk anna-macbook/workspaces is 91% full — on win-ws-07."}</NameText></p>);
    expect(parts(container)).toEqual(["anna-macbook/", "workspaces", "win-ws-07"]);
    expect(container.textContent).toBe("Disk anna-macbook/workspaces is 91% full — on win-ws-07.");
  });
});

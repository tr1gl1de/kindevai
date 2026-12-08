import { render } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { CliText } from "./CliText";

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

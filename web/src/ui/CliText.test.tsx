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
});

// KIN-497: the agent's tool calls in a chat, as in an IDE's agent panel: a quiet row per call, its input and output
// folded under it, as text only.
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { I18nextProvider } from "react-i18next";
import { describe, expect, it } from "vitest";
import type { ToolCall } from "../api/types";
import { expectAccessible, renderWithI18n } from "../test/render";
import { ToolCallList } from "./ToolCalls";

const at = "2026-12-17T09:00:00Z";
const bash: ToolCall = { id: "a", tool: "Bash", summary: "go test ./...", input: '{"command":"go test ./..."}', output: "ok  \tpkg\t0.1s", status: "done", at, durationMs: 2000 };
const read: ToolCall = { id: "b", tool: "Read", summary: "<b>a.go</b>", input: '{"file_path":"<b>a.go</b>"}', output: "<script>alert(1)</script>", status: "failed", at, durationMs: 300 };
const grep: ToolCall = { id: "c", tool: "Grep", summary: "TODO", input: '{"pattern":"TODO"}', status: "running", at };

describe("ToolCallList", () => {
  it("shows each call as a row with its tool, summary, status and time; input and output open under it as text", async () => {
    const user = userEvent.setup();
    const { container } = await renderWithI18n(<ToolCallList tools={{ calls: [bash, read] }} />);
    expect(screen.getByRole("button", { name: /^Used 2 tools ?1 failed/ })).toHaveAttribute("aria-expanded", "true"); // KIN-677: a group is one row, open for a failure
    const row = screen.getByRole("button", { name: /Bash.*Done.*2 sec.*go test/ });
    expect(screen.getByRole("button", { name: /^Read.*Failed/ })).toBeInTheDocument();
    await user.click(row);
    const input = screen.getAllByLabelText("Input")[0]!;
    expect(input).toBeVisible();
    expect(input.textContent).toBe('{\n  "command": "go test ./..."\n}');
    expect(screen.getAllByLabelText("Output")[0]).toHaveTextContent("ok pkg 0.1s");
    await user.click(screen.getByRole("button", { name: /^Read/ }));
    // Untrusted text stays text: no element is made of it.
    expect(container.querySelector("script, b")).toBeNull();
    expect(screen.getAllByLabelText("Output")[1]!.textContent).toBe("<script>alert(1)</script>");
    await expectAccessible(container);
  });

  it("folds many calls under one row that names how many and the newest, running while one runs", async () => {
    const user = userEvent.setup();
    await renderWithI18n(<ToolCallList tools={{ calls: [bash, read, bash, grep], earlier: true }} />);
    const group = screen.getByRole("button", { name: /Used 4 tools.*In progress.*Grep TODO/ });
    expect(screen.queryByRole("button", { name: /^Bash/ })).toBeNull(); // folded: out of the accessibility tree
    await user.click(group);
    const list = screen.getByRole("list", { name: "Tool calls" });
    expect(within(list).getAllByRole("listitem")).toHaveLength(4);
    expect(screen.getByText("Earlier tool calls are not shown.")).toBeVisible();
  });

  it("says when a finished call gave nothing back and shows nothing without calls", async () => {
    const user = userEvent.setup();
    const { container, rerender, i18n } = await renderWithI18n(<ToolCallList tools={{ calls: [{ tool: "Write", at, status: "done", durationMs: 5 }] }} />);
    await user.click(screen.getByRole("button", { name: /Write/ }));
    expect(screen.getByText("No output")).toBeVisible();
    rerender(<I18nextProvider i18n={i18n}><ToolCallList tools={{ calls: [] }} /></I18nextProvider>);
    expect(container).toBeEmptyDOMElement();
  });
});

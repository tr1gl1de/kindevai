import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, ws } from "msw";
import { describe, expect, it, vi } from "vitest";
import type { Runner } from "../../../api/types";
import { json, owner, server } from "../../../test/msw";
import { expectAccessible, expectStatus, renderApp } from "../../../test/render";

// jsdom has no layout or canvas: a stand-in records what the panel does with the terminal.
const fake = vi.hoisted(() => {
  class FakeTerminal {
    static last: FakeTerminal | null = null;
    options: Record<string, unknown>;
    cols = 80;
    rows = 24;
    modes = { applicationCursorKeysMode: false };
    written: string[] = [];
    selection = "";
    keyHandler: ((e: KeyboardEvent) => boolean) | null = null;
    private data: ((d: string) => void)[] = [];
    private resized: ((s: { cols: number; rows: number }) => void)[] = [];
    readonly textarea = document.createElement("textarea");
    constructor(opts: Record<string, unknown>) {
      this.options = { ...opts };
      this.textarea.setAttribute("aria-label", "Terminal input");
      FakeTerminal.last = this;
    }
    loadAddon() {}
    open(el: HTMLElement) {
      el.appendChild(this.textarea);
    }
    onData(fn: (d: string) => void) {
      this.data.push(fn);
      return { dispose: () => {} };
    }
    onResize(fn: (s: { cols: number; rows: number }) => void) {
      this.resized.push(fn);
      return { dispose: () => {} };
    }
    attachCustomKeyEventHandler(fn: (e: KeyboardEvent) => boolean) {
      this.keyHandler = fn;
    }
    write(d: string | Uint8Array) {
      this.written.push(typeof d === "string" ? d : new TextDecoder().decode(d));
    }
    focus() {
      this.textarea.focus();
    }
    blur() {
      this.textarea.blur();
    }
    hasSelection() {
      return this.selection !== "";
    }
    getSelection() {
      return this.selection;
    }
    paste(text: string) {
      this.type(text);
    }
    /** What xterm does when the user types into it. */
    type(d: string) {
      this.data.forEach((f) => f(d));
    }
    resize(cols: number, rows: number) {
      this.cols = cols;
      this.rows = rows;
      this.resized.forEach((f) => f({ cols, rows }));
    }
    dispose() {}
  }
  return { FakeTerminal };
});
vi.mock("@xterm/xterm", () => ({ Terminal: fake.FakeTerminal }));
vi.mock("@xterm/addon-fit", () => ({ FitAddon: class { fit() {} } }));

const runner: Runner = {
  id: "r1",
  status: "approved",
  fingerprint: "SHA256:x",
  publicKey: "k",
  hostname: "wsl-box",
  os: "linux",
  arch: "amd64",
  version: "0.1.0",
  enrolledAt: "2026-11-24T10:00:00Z",
  approvedAt: "2026-11-24T10:05:00Z",
  disabledAt: null,
  revokedAt: null,
  lastSeenAt: null,
  projects: [],
  availability: "online",
  lastHeartbeatAt: null,
  capabilities: { os: "linux", arch: "amd64", wsl: false, strictEgress: false, tools: [], terminal: true, reportedAt: "2026-11-24T11:00:00Z" },
};

const link = ws.link("ws://*/api/runners/:id/terminal");
const opened = { type: "opened", session: "S1", runnerId: "r1", recording: true, idleTimeoutSeconds: 900, maxDurationSeconds: 3600, expiresAt: 4_000_000_000 };

/** A runner page whose terminal answers like the KIN-139 broker; returns what the browser sent. */
function serve(r: Runner = runner, status: object = { available: true, recording: true }) {
  const sent: unknown[] = [];
  const urls: string[] = [];
  const conn: { send?: (d: string) => void; close?: () => void } = {};
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/runners/r1", () => json(r)),
    http.get("/api/runners/r1/terminal/status", () => json(status)),
    http.get("/api/auth/step-up", () => json({ methods: ["password"] })),
    http.post("/api/auth/step-up", () => json({ status: "granted", scope: "terminal:r1", method: "password", expiresAt: "x" })),
    link.addEventListener("connection", ({ client }) => {
      urls.push(client.url.toString());
      conn.send = (d) => client.send(d);
      conn.close = () => setTimeout(() => client.close(), 10);
      client.send(JSON.stringify(opened));
      client.send(new Uint8Array([0x24, 0x20])); // "$ "
      client.addEventListener("message", (e) => {
        if (typeof e.data === "string") {
          const f = JSON.parse(e.data) as { type: string };
          sent.push(f);
          if (f.type === "close") {
            client.send(JSON.stringify({ type: "exit", reason: "closed", code: 0 }));
            conn.close!();
          }
        } else sent.push(new TextDecoder().decode(e.data as ArrayBuffer));
      });
    }),
  );
  return { sent, urls, conn };
}

async function openTerminal(user: ReturnType<typeof userEvent.setup>) {
  const card = await screen.findByRole("region", { name: "Machine terminal" });
  await user.click(within(card).getByRole("button", { name: "Open terminal" }));
  const dialog = await screen.findByRole("alertdialog");
  expect(dialog).toHaveAccessibleDescription(/Open a terminal on machine wsl-box/);
  await user.type(await within(dialog).findByLabelText("Your password"), "secret");
  await user.click(within(dialog).getByRole("button", { name: "Confirm with password" }));
  await within(card).findByText("Connected");
  return card;
}

describe("runner terminal (KIN-140)", () => {
  it("explains a runner without --allow-terminal and offers no terminal", async () => {
    serve({ ...runner, capabilities: { ...runner.capabilities!, terminal: false } });
    const { container } = await renderApp("/machines/r1?tab=access");
    const card = await screen.findByRole("region", { name: "Machine terminal" });
    expect(within(card).getByText("--allow-terminal", { selector: "code" }).parentElement).toHaveTextContent(
      "Turned off on the machine. Start the Kindevai program there with --allow-terminal",
    );
    expect(within(card).queryByRole("button", { name: "Open terminal" })).toBeNull();
    await expectAccessible(container);
  });

  it("is not on the page for a runner that is not approved", async () => {
    serve({ ...runner, status: "disabled" });
    await renderApp("/machines/r1?tab=access");
    await screen.findByRole("region", { name: "Capabilities" });
    expect(screen.queryByRole("region", { name: "Machine terminal" })).toBeNull();
  });

  it("asks the Control Plane first, so a busy runner does not use up a step-up", async () => {
    serve(runner, { available: false, error: "terminal_busy", recording: false });
    await renderApp("/machines/r1?tab=access");
    const user = userEvent.setup();
    const card = await screen.findByRole("region", { name: "Machine terminal" });
    expect(within(card).getByText(/Runs outside the task sandbox as the user the Kindevai program runs as/)).toBeInTheDocument();
    await user.click(within(card).getByRole("button", { name: "Open terminal" }));
    expect(await within(card).findByText(/Another terminal session is already open/)).toBeInTheDocument();
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("opens after the step-up: warning, timers, output, size in the URL; End session closes without reconnecting", async () => {
    const { sent, urls } = serve();
    const { container } = await renderApp("/machines/r1?tab=access");
    const user = userEvent.setup();
    const card = await openTerminal(user);
    expect(urls).toHaveLength(1);
    expect(urls[0]).toMatch(/\/api\/runners\/r1\/terminal\?cols=80&rows=24$/);
    const term = fake.FakeTerminal.last!;
    expect(term.options.screenReaderMode).toBe(true);
    await waitFor(() => expect(term.written.join("")).toBe("$ "));
    expect(within(card).getByText(/Runs outside the task sandbox as the user the Kindevai program runs as\. Actions are audited\./)).toBeInTheDocument();
    expect(within(card).getByText(/This session is recorded/)).toBeInTheDocument();
    expect(await within(card).findByRole("timer")).toHaveTextContent(/Ends after 1\d:\d\d without input · at most (60:00|59:\d\d) left/);
    await expectAccessible(container);

    act(() => term.type("whoami\r"));
    act(() => term.resize(100, 30));
    await waitFor(() => expect(sent).toEqual(["whoami\r", { type: "resize", cols: 100, rows: 30 }]));

    await user.click(within(card).getByRole("button", { name: "End session" }));
    const confirm = await screen.findByRole("alertdialog", { name: "End the terminal session?" });
    await user.click(within(confirm).getByRole("button", { name: "End session" }));
    expect(await within(card).findByText("Session ended: closed")).toBeInTheDocument();
    expect(sent.at(-1)).toEqual({ type: "close" });
    expect(within(card).getByRole("button", { name: "Open a new session" })).toBeInTheDocument();
    expect(within(card).queryByRole("toolbar", { name: "Extra keys" })).toBeNull();
    await new Promise((r) => setTimeout(r, 50));
    expect(urls).toHaveLength(1); // no automatic reconnect
  });

  it("adds its lazily loaded strings without updating the rest of the app while it renders (KIN-228)", async () => {
    serve();
    const errors = vi.spyOn(console, "error");
    try {
      const user = userEvent.setup();
      await renderApp("/machines/r1?tab=access");
      await openTerminal(user);
      const updatesInRender = errors.mock.calls.filter((args) => String(args[0]).includes("Cannot update a component"));
      expect(updatesInRender).toEqual([]);
    } finally {
      errors.mockRestore();
    }
  });

  it("extra keys send the right sequences; Ctrl and Alt latch for the next key", async () => {
    const { sent } = serve();
    await renderApp("/machines/r1?tab=access");
    const user = userEvent.setup();
    const card = await openTerminal(user);
    const keys = within(card).getByRole("toolbar", { name: "Extra keys" });
    const term = fake.FakeTerminal.last!;
    await user.click(within(keys).getByRole("button", { name: "Escape" }));
    await user.click(within(keys).getByRole("button", { name: "Tab" }));
    await user.click(within(keys).getByRole("button", { name: "Arrow up" }));
    await user.click(within(keys).getByRole("button", { name: "Vertical bar" }));
    const ctrl = within(keys).getByRole("button", { name: /^Control/ });
    await user.click(ctrl);
    expect(ctrl).toHaveAttribute("aria-pressed", "true");
    act(() => term.type("c")); // from the phone's keyboard
    expect(ctrl).toHaveAttribute("aria-pressed", "false");
    await user.click(within(keys).getByRole("button", { name: /^Alt/ }));
    await user.click(within(keys).getByRole("button", { name: "Arrow left" }));
    term.modes.applicationCursorKeysMode = true; // e.g. inside vim
    await user.click(within(keys).getByRole("button", { name: "Arrow down" }));
    for (const name of ["Tilde", "Slash", "Hyphen", "Arrow right"]) await user.click(within(keys).getByRole("button", { name }));
    await waitFor(() =>
      expect(sent).toEqual(["\x1b", "\t", "\x1b[A", "|", "\x03", "\x1b[1;3D", "\x1bOB", "~", "/", "-", "\x1bOC"]),
    );
    expect(document.activeElement).toBe(term.textarea); // the keys keep the terminal focused
  });

  it("shows the server's one-minute warning, copies and pastes, and leaves on Esc Esc", async () => {
    const { conn, sent } = serve();
    const write = vi.fn<(s: string) => Promise<void>>().mockResolvedValue();
    await renderApp("/machines/r1?tab=access");
    const user = userEvent.setup(); // installs its own clipboard stub: replace it after
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText: write, readText: () => Promise.resolve("c") } });
    const card = await openTerminal(user);
    act(() => conn.send!(JSON.stringify({ type: "warning", reason: "max_duration", secondsLeft: 60 })));
    expect(await within(card).findByRole("alert")).toHaveTextContent("The session reaches its time limit in 60 s.");

    const term = fake.FakeTerminal.last!;
    term.selection = "uid=1000";
    await user.click(within(card).getByRole("button", { name: "Copy" }));
    expect(write).toHaveBeenCalledWith("uid=1000");
    await expectStatus("Copied to the clipboard");
    await user.click(within(card).getByRole("button", { name: /^Control/ }));
    await user.click(within(card).getByRole("button", { name: "Paste" }));
    await waitFor(() => expect(sent).toContain("c")); // a latched Ctrl never turns pasted text into Ctrl+C
    expect(sent).not.toContain("\x03");

    act(() => term.focus());
    const k1 = new KeyboardEvent("keydown", { key: "Escape" });
    Object.defineProperty(k1, "timeStamp", { value: 1000 });
    const k2 = new KeyboardEvent("keydown", { key: "Escape" });
    Object.defineProperty(k2, "timeStamp", { value: 1200 });
    expect(term.keyHandler!(k1)).toBe(true); // the first Esc goes to the shell
    act(() => void term.keyHandler!(k2));
    expect(document.activeElement).toBe(within(card).getByRole("button", { name: "Copy" }));
  });

  it("speaks Russian, the lazily added panel strings too", async () => {
    serve();
    await renderApp("/machines/r1?tab=access", "ru");
    const user = userEvent.setup();
    const card = await screen.findByRole("region", { name: "Терминал машины" });
    expect(within(card).getByText(/Работает вне песочницы задачи от имени пользователя, под которым запущена программа Kindevai/)).toBeInTheDocument();
    await user.click(within(card).getByRole("button", { name: "Открыть терминал" }));
    const dialog = await screen.findByRole("alertdialog");
    await user.type(await within(dialog).findByLabelText("Ваш пароль"), "secret");
    await user.click(within(dialog).getByRole("button", { name: "Подтвердить паролем" }));
    expect(await within(card).findByText("Подключено")).toBeInTheDocument();
    expect(within(card).getByRole("toolbar", { name: "Дополнительные клавиши" })).toBeInTheDocument();
    expect(within(card).getByRole("button", { name: "Завершить сессию" })).toBeInTheDocument();
  });
});

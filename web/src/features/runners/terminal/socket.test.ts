import { ws } from "msw";
import { afterEach, describe, expect, it, vi } from "vitest";
import { server } from "../../../test/msw";
import { TerminalSocket, terminalURL, type TerminalEvents } from "./socket";

const link = ws.link("ws://*/api/runners/:id/terminal");

function events() {
  return {
    output: vi.fn<TerminalEvents["output"]>(),
    opened: vi.fn<TerminalEvents["opened"]>(),
    warning: vi.fn<TerminalEvents["warning"]>(),
    ended: vi.fn<TerminalEvents["ended"]>(),
  };
}

afterEach(() => vi.restoreAllMocks());

describe("terminal socket (KIN-139 frame protocol)", () => {
  it("builds the same-origin ws/wss URL with the size", () => {
    expect(terminalURL("r 1", 120, 40, new URL("https://k.example.com/runners/r1"))).toBe(
      "wss://k.example.com/api/runners/r%201/terminal?cols=120&rows=40",
    );
    expect(terminalURL("r1", 80, 24, new URL("http://localhost:8240/"))).toBe("ws://localhost:8240/api/runners/r1/terminal?cols=80&rows=24");
  });

  it("relays opened, output, warning and exit; keystrokes go as binary, resize and close as JSON", async () => {
    const got: unknown[] = [];
    server.use(
      link.addEventListener("connection", ({ client }) => {
        client.send(JSON.stringify({ type: "opened", session: "S1", runnerId: "r1", recording: false, idleTimeoutSeconds: 900, maxDurationSeconds: 3600, expiresAt: 2_000_000_000 }));
        client.send(new Uint8Array([0x24, 0x20])); // "$ "
        client.addEventListener("message", (e) => {
          got.push(typeof e.data === "string" ? JSON.parse(e.data) : new TextDecoder().decode(e.data as ArrayBuffer));
          if (typeof e.data === "string" && JSON.parse(e.data).type === "close") {
            client.send(JSON.stringify({ type: "warning", reason: "idle_timeout", secondsLeft: 60 }));
            client.send(JSON.stringify({ type: "exit", reason: "closed", code: 0 }));
            setTimeout(() => client.close(), 10); // the mock would deliver the close before the queued frames
          }
        });
      }),
    );
    const ev = events();
    const s = new TerminalSocket(terminalURL("r1", 80, 24, new URL("http://localhost/")), ev);
    await vi.waitFor(() => expect(ev.opened).toHaveBeenCalledWith(expect.objectContaining({ session: "S1", idleTimeoutSeconds: 900 })));
    await vi.waitFor(() => expect(ev.output).toHaveBeenCalled());
    expect(new TextDecoder().decode(ev.output.mock.calls[0]![0])).toBe("$ ");
    s.input("ls\r");
    s.resize(100, 30);
    s.close();
    await vi.waitFor(() => expect(ev.ended).toHaveBeenCalledWith({ reason: "closed", code: 0 }));
    expect(ev.warning).toHaveBeenCalledWith({ reason: "idle_timeout", secondsLeft: 60 });
    expect(got).toEqual(["ls\r", { type: "resize", cols: 100, rows: 30 }, { type: "close" }]);
    expect(ev.ended).toHaveBeenCalledTimes(1);
  });

  it("reports a dropped connection without an exit frame as disconnected, once", async () => {
    server.use(link.addEventListener("connection", ({ client }) => client.close(1011, "gone")));
    const ev = events();
    const sock = new TerminalSocket(terminalURL("r1", 80, 24, new URL("http://localhost/")), ev);
    expect(sock).toBeInstanceOf(TerminalSocket);
    await vi.waitFor(() => expect(ev.ended).toHaveBeenCalledWith({ reason: "disconnected", code: -1 }));
    expect(ev.opened).not.toHaveBeenCalled();
    expect(ev.ended).toHaveBeenCalledTimes(1);
  });
});

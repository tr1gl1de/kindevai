/**
 * The browser end of the runner terminal WebSocket (KIN-139 protocol, KB KIN-A-29): binary frames carry keystrokes
 * up and output down; text frames are JSON — up: resize, close; down: opened (first), warning (a minute before the
 * session is ended), exit (last). There is no automatic reconnect: every session needs a fresh step-up.
 */

export interface OpenedFrame {
  session: string;
  runnerId: string;
  recording: boolean;
  idleTimeoutSeconds: number;
  maxDurationSeconds: number;
  /** Unix seconds: the session's grant expires then at the latest. */
  expiresAt: number;
}

export interface WarningFrame {
  reason: "idle_timeout" | "max_duration" | string;
  secondsLeft: number;
}

/** reason is the server's close reason, or "disconnected" when the socket ended without one. */
export interface ExitFrame {
  reason: string;
  code: number;
}

export interface TerminalEvents {
  opened(f: OpenedFrame): void;
  output(data: Uint8Array): void;
  warning(f: WarningFrame): void;
  ended(f: ExitFrame): void;
}

/** The same-origin WebSocket URL of a runner's terminal (cookies authenticate it; the server checks Origin). */
export function terminalURL(runnerId: string, cols: number, rows: number, loc: URL = new URL(window.location.href)): string {
  const scheme = loc.protocol === "https:" ? "wss:" : "ws:";
  return `${scheme}//${loc.host}/api/runners/${encodeURIComponent(runnerId)}/terminal?cols=${cols}&rows=${rows}`;
}

export class TerminalSocket {
  private readonly ws: WebSocket;
  private readonly enc = new TextEncoder();
  private done = false;

  constructor(url: string, private readonly ev: TerminalEvents) {
    this.ws = new WebSocket(url);
    this.ws.binaryType = "arraybuffer";
    this.ws.addEventListener("message", (e: MessageEvent) => this.onMessage(e.data));
    // A refused handshake (no step-up, cross-origin, busy) also lands here: browsers do not expose its status.
    this.ws.addEventListener("close", () => this.end({ reason: "disconnected", code: -1 }));
  }

  private onMessage(data: unknown) {
    if (typeof data !== "string") {
      // binaryType is arraybuffer; checked by tag, as a buffer may come from another realm (a mocked socket).
      if (ArrayBuffer.isView(data)) this.ev.output(new Uint8Array(data.buffer, data.byteOffset, data.byteLength));
      else if (Object.prototype.toString.call(data) === "[object ArrayBuffer]") this.ev.output(new Uint8Array(data as ArrayBuffer));
      return;
    }
    let f: { type?: string } & Record<string, unknown>;
    try {
      f = JSON.parse(data) as typeof f;
    } catch {
      return;
    }
    if (f.type === "opened") this.ev.opened(f as unknown as OpenedFrame);
    else if (f.type === "warning") this.ev.warning({ reason: String(f.reason), secondsLeft: Number(f.secondsLeft) });
    else if (f.type === "exit") this.end({ reason: String(f.reason), code: Number(f.code) });
  }

  private end(f: ExitFrame) {
    if (this.done) return;
    this.done = true;
    this.ev.ended(f);
  }

  private send(data: string | Uint8Array<ArrayBuffer>) {
    if (this.ws.readyState === WebSocket.OPEN) this.ws.send(data);
  }

  /** Keystrokes and pasted text, as UTF-8 bytes. */
  input(data: string) {
    if (data) this.send(this.enc.encode(data));
  }

  resize(cols: number, rows: number) {
    this.send(JSON.stringify({ type: "resize", cols, rows }));
  }

  /** Asks the server to end the session; the exit frame follows. */
  close() {
    this.send(JSON.stringify({ type: "close" }));
  }

  /** Drops the socket without waiting (the page is leaving); the server ends the session as client_gone. */
  dispose() {
    this.done = true;
    this.ws.close();
  }
}

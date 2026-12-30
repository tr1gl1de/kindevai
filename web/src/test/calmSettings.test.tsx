// KIN-681: calm sign-in, setup, settings and service pages (docs/design/calm-ui.md). jsdom has no layout, so the sheets
// are read as the contract for what cannot be rendered.
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type { MaintenanceStatus, Me } from "../api/types";
import { fill, renderApp, renderWithI18n } from "./render";
import { json, owner, server } from "./msw";
import { SecretField } from "../ui/SecretField";

const src = join(dirname(fileURLToPath(import.meta.url)), "..");
const sheet = (path: string) => readFileSync(`${src}/${path}`, "utf8").replace(/\/\*[\s\S]*?\*\//g, "");
/** The declarations of the first rule written for exactly this selector. */
const rule = (css: string, selector: string) =>
  new RegExp(`(?:^|\\})\\s*${selector.replace(/[.*+?^${}()|[\]\\>]/g, "\\$&")}\\s*\\{([^{}]*)\\}`, "m").exec(css)?.[1] ?? "";

const primaries = () => [...document.querySelectorAll(".button.primary")].map((b) => b.textContent);
const signedIn = (extra: Partial<Me> = {}) => server.use(http.get("/api/auth/me", () => json({ ...owner, hasPassword: true, ...extra })));
/** The words are folded away: in the page, under a closed "Learn more". */
const folding = (text: RegExp) => screen.getByText(text).closest("details");

describe("criterion 1: sign-in and setup are a narrow, quiet column", () => {
  it("narrows the column and keeps the comb behind it faint", () => {
    const auth = sheet("styles/auth.css");
    expect(rule(auth, ".auth-card")).toContain("max-width: 400px");
    expect(rule(auth, ".comb")).toContain("opacity: 0.5");
    expect(rule(auth, ".cli-command code")).toContain("var(--well)");
    expect(rule(auth, ".cli-command code")).not.toContain("border:");
  });

  it("does not let Show password look like a second main button", async () => {
    await renderApp("/");
    expect(await screen.findByRole("button", { name: "Show password" })).toHaveClass("button", "ghost");
    expect(primaries()).toEqual(["Sign in"]);
  });

  it("keeps the reveal button of a secret quiet too", async () => {
    await renderWithI18n(<SecretField label="Token" />);
    expect(screen.getByRole("button", { name: "Show: Token" })).toHaveClass("ghost");
  });
});

describe("criterion 1: one main button on each sign-in screen", () => {
  it("in the setup wizard", async () => {
    server.use(http.get("/api/setup/status", () => json({ setupRequired: true })));
    await renderApp("/");
    await screen.findByRole("button", { name: "Create Owner and finish setup" });
    expect(primaries()).toEqual(["Create Owner and finish setup"]);
  });

  it("keeps the password submit main on the forced first sign-in screen, before anything is typed", async () => {
    signedIn({ mustChangePassword: true });
    await renderApp("/");
    await screen.findByRole("button", { name: "Save password" });
    expect(primaries()).toEqual(["Save password"]);
  });
});

/** Account → Security with every action on offer: passkeys can be added and Telegram can be linked. */
async function security(telegram: object, run: () => Promise<void>) {
  signedIn();
  server.use(http.get("/api/telegram/link", () => json({ configured: true, identity: null, request: null, ...telegram })));
  Object.defineProperty(window, "PublicKeyCredential", { value: function PublicKeyCredential() {}, configurable: true });
  Object.defineProperty(navigator, "credentials", { value: { create: () => Promise.resolve(null), get: () => Promise.resolve(null) }, configurable: true });
  try {
    await renderApp("/account/security");
    await screen.findByRole("button", { name: "Add a passkey" });
    await run();
  } finally {
    Reflect.deleteProperty(window, "PublicKeyCredential");
    Reflect.deleteProperty(navigator, "credentials");
  }
}

describe("criterion 2: settings are one airy list, one main button in view", () => {
  it("lists the sections as rows without cards, in one column", async () => {
    signedIn();
    await renderApp("/settings");
    const list = (await screen.findByRole("link", { name: "Network" })).closest("ul")!;
    expect(list.querySelector(".card")).toBeNull();
    expect(rule(sheet("features/settings/settingsHub.css"), ".settings-list")).not.toContain("repeat(");
  });

  it("leaves Security with the passkey button alone until a new password is typed", async () => {
    await security({}, async () => {
      await screen.findByRole("button", { name: "Link Telegram" });
      expect(primaries()).toEqual(["Add a passkey"]);
      const user = userEvent.setup();
      // A password manager fills the current password on load: that alone moves nothing.
      await fill(user, screen.getByLabelText("Current password"), "filled by a manager");
      expect(primaries()).toEqual(["Add a passkey"]);
      await fill(user, screen.getByLabelText("New password"), "a long new password");
      expect(primaries()).toEqual(["Save password"]);
      await user.clear(screen.getByLabelText("New password"));
      expect(primaries()).toEqual(["Add a passkey"]);
    });
  });

  it("gives the one main button to a typed Telegram code, a new password typed beside it or not", async () => {
    const request = { state: "awaiting_code", expiresAt: "2026-12-24T12:10:00Z", telegramName: "@ann" };
    await security({ request }, async () => {
      const code = await screen.findByLabelText("Code from Telegram");
      expect(primaries()).toEqual(["Add a passkey"]);
      const user = userEvent.setup();
      await fill(user, screen.getByLabelText("New password"), "a long new password");
      await fill(user, code, "123456");
      expect(primaries()).toEqual(["Link this account"]);
      await user.clear(code);
      expect(primaries()).toEqual(["Save password"]);
    });
  });

  it("asks nothing loud of the review period", async () => {
    signedIn();
    server.use(http.get("/api/audit/review", () => json({ since: "2026-12-01T09:00:00Z", items: [], changes: [], truncated: false })));
    await renderApp("/audit/review");
    expect(await screen.findByRole("button", { name: "Show changes" })).not.toHaveClass("primary");
  });

  it("keeps Done beside a one-time secret quiet", async () => {
    signedIn();
    server.use(
      http.get("/api/users", () => json([{ ...owner, disabled: false }])),
      http.post("/api/users", () => json({ user: { id: "u2", login: "carol", role: "user", disabled: false, mustChangePassword: true }, temporaryPassword: "Tmp7pass8word9xy" }, 201)),
    );
    await renderApp("/users");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "New account" }));
    const form = screen.getByRole("dialog", { name: "New account" });
    await fill(user, within(form).getByLabelText("Login"), "carol");
    await user.click(within(form).getByRole("button", { name: "Create account" }));
    const secret = await screen.findByRole("region", { name: "Temporary password for carol" });
    expect(within(secret).getByRole("button", { name: "Done" })).not.toHaveClass("primary");
  });

  it("says neutral states in plain words", async () => {
    signedIn();
    server.use(
      http.get("/api/users", () => json([{ ...owner, disabled: false }])),
      http.get("/api/invitations", () => json([{ id: "i1", projectId: "p1", projectName: "Web", role: "member", state: "pending", createdAt: "2026-12-01T10:00:00Z", expiresAt: "2027-01-01T10:00:00Z" }])),
    );
    await renderApp("/users");
    await screen.findByRole("cell", { name: "Web" });
    expect(document.querySelectorAll("table .badge")).toHaveLength(0);
  });

  it("writes how a session signed in as part of its meta line", async () => {
    signedIn();
    server.use(http.get("/api/auth/sessions", () => json({ sessions: [{ id: "s1", via: "password", browser: "Firefox", os: "Linux", network: "", createdAt: "2026-12-07T08:00:00Z", lastSeenAt: "2026-12-07T09:00:00Z", current: true }] })));
    await renderApp("/account/security");
    const row = within(await screen.findByRole("list", { name: "Your sessions" })).getByRole("listitem");
    expect(row.querySelector(".session-meta")).toHaveTextContent(/password/i);
    expect(row.querySelector(".badge")).toBeNull();
  });

  it("makes updating the maintenance reason the main button only once the reason changes", async () => {
    signedIn();
    const on: MaintenanceStatus = { enabled: true, reason: "Moving", since: "2026-11-25T12:00:00Z", by: "owner", activeAttempts: 0 };
    server.use(http.get("/api/maintenance", () => json(on)));
    await renderApp("/settings/maintenance");
    const update = await screen.findByRole("button", { name: "Update reason" });
    expect(update).not.toHaveClass("primary");
    await fill(userEvent.setup(), screen.getByLabelText("Reason (shown to everyone)"), " soon");
    expect(update).toHaveClass("primary");
  });
});

describe("criterion 3: long explanations are folded", () => {
  it("keeps the warning about the key beside the command and folds the rest of the backup text", async () => {
    signedIn();
    await renderApp("/settings/maintenance");
    await screen.findByRole("heading", { name: "Backup and move" });
    expect(screen.getByText(/without it the backup cannot be opened/).closest("details")).toBeNull();
    expect(screen.getByText(/keep it apart from the archive/i).closest("details")).toBeNull();
    expect(folding(/see the README/)).toBeInstanceOf(HTMLDetailsElement);
    expect(folding(/see the README/)).not.toHaveAttribute("open");
  });

  it("folds why a setup step is needed", async () => {
    signedIn();
    server.use(
      http.get("/api/setup/guide", () => json({ dismissed: false, dismissedAt: null, hasRepository: false, repository: null, hasPullRequest: false, sampleTaskId: "", usesYouTrack: false, publicUrl: "" })),
      http.get("/api/integrations", () => json({ youtrack: null, github: null })),
    );
    await renderApp("/setup");
    await screen.findByRole("button", { name: "Connect GitHub" });
    expect(folding(/a key of its own/)).toBeInstanceOf(HTMLDetailsElement);
    expect(folding(/a key of its own/)).not.toHaveAttribute("open");
  });

  it("folds what the Owner and a user may see on the Users page", async () => {
    signedIn();
    await renderApp("/users");
    await screen.findByRole("heading", { level: 1 });
    expect(folding(/The Owner sees and changes everything/)).toBeInstanceOf(HTMLDetailsElement);
    expect(folding(/The Owner sees and changes everything/)).not.toHaveAttribute("open");
  });

  it("folds what an MCP token can and cannot do", async () => {
    signedIn();
    server.use(http.get("/api/mcp/tokens", () => json({ serverUrl: "https://p.example/mcp", tokens: [] })));
    await renderApp("/account/mcp");
    const limits = await screen.findByRole("region", { name: "What an agent can do" });
    expect(limits.querySelector("details")).not.toHaveAttribute("open");
    expect(within(limits).getByText("Merge into main or dev, or approve a merge")).toBeInTheDocument();
  });

  it("folds the advice about an unknown session", async () => {
    signedIn();
    await renderApp("/account/security");
    await screen.findByRole("heading", { name: "Active sessions" });
    expect(folding(/If you don't recognise one/)).toBeInstanceOf(HTMLDetailsElement);
    expect(folding(/If you don't recognise one/)).not.toHaveAttribute("open");
  });
});

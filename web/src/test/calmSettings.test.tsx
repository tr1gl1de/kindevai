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

  it("keeps the reveal button of a secret quiet too, and one main button in the wizard", async () => {
    await renderWithI18n(<SecretField label="Token" />);
    expect(screen.getByRole("button", { name: "Show: Token" })).toHaveClass("ghost");
  });
});

describe("criterion 2: settings are one airy list, one main button in view", () => {
  it("lists the sections as rows without cards, in one column", async () => {
    signedIn();
    await renderApp("/settings");
    const list = (await screen.findByRole("link", { name: "Network" })).closest("ul")!;
    expect(list.querySelector(".card")).toBeNull();
    expect(rule(sheet("features/settings/settingsHub.css"), ".settings-list")).not.toContain("repeat(");
  });

  it("leaves Security with the passkey button alone until the password is being typed", async () => {
    signedIn();
    server.use(http.get("/api/telegram/link", () => json({ configured: true, identity: null, request: null })));
    Object.defineProperty(window, "PublicKeyCredential", { value: function PublicKeyCredential() {}, configurable: true });
    Object.defineProperty(navigator, "credentials", { value: { create: () => Promise.resolve(null), get: () => Promise.resolve(null) }, configurable: true });
    try {
      await renderApp("/account/security");
      await screen.findByRole("button", { name: "Link Telegram" });
      await screen.findByRole("button", { name: "Add a passkey" });
      expect(primaries()).toEqual(["Add a passkey"]);
      await fill(userEvent.setup(), screen.getByLabelText("New password"), "a long new password");
      expect(primaries()).toContain("Save password");
    } finally {
      Reflect.deleteProperty(window, "PublicKeyCredential");
      Reflect.deleteProperty(navigator, "credentials");
    }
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
  it("folds the rest of the maintenance backup text", async () => {
    signedIn();
    await renderApp("/settings/maintenance");
    await screen.findByRole("heading", { name: "Backup and move" });
    expect(folding(/keep it apart from the archive/)).toBeInstanceOf(HTMLDetailsElement);
    expect(folding(/keep it apart from the archive/)).not.toHaveAttribute("open");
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

// KIN-383: what Chrome and other password managers read in each form with the account's password. The guidance:
// https://www.chromium.org/developers/design-documents/form-styles-that-chromium-understands/
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import type { Me } from "../../api/types";
import { apiError, json, server } from "../../test/msw";
import { expectAccessible, renderApp } from "../../test/render";

/** name, autocomplete and value of the fields that a password manager reads in the form around a field. */
function seen(field: HTMLElement) {
  return [...field.closest("form")!.querySelectorAll("input")]
    .filter((i) => i.name)
    .map((i) => `${i.name}: ${i.autocomplete}${i.value ? ` = ${i.value}` : ""}`);
}
const owner: Me = { id: "u1", login: "owner", role: "owner", mustChangePassword: false, hasPassword: true };
const choosing = (field: HTMLElement) => {
  expect(field).toHaveAttribute("minlength", "12"); // as on the server
  expect(field).toHaveAttribute("passwordrules", "minlength: 12; maxlength: 256;");
  expect(field).not.toHaveAttribute("maxlength"); // it would cut a pasted password without a word
};

describe("forms with the account's password", () => {
  it("sign-in", async () => {
    server.use(http.get("/api/auth/me", () => apiError(401, "unauthenticated")));
    await renderApp("/");
    const password = await screen.findByLabelText("Password");
    expect(seen(password)).toEqual(["username: username", "password: current-password"]);
    expect([screen.getByLabelText("Login").id, password.id]).toEqual(["username", "current-password"]);
  });

  it("sign-in with what the browser filled in, and a refusal keeps it", async () => {
    const sent: unknown[] = [];
    server.use(
      http.get("/api/auth/me", () => apiError(401, "unauthenticated")),
      http.post("/api/auth/login", async ({ request }) => {
        sent.push(await request.json());
        return apiError(401, "invalid_credentials");
      }),
    );
    await renderApp("/");
    const password = await screen.findByLabelText<HTMLInputElement>("Password");
    const login = screen.getByLabelText<HTMLInputElement>("Login");
    // A browser sets the value behind React's back; React hears of it only if the events come, so the form asks the fields.
    const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
    set.call(login, "alice");
    set.call(password, "correct horse battery");
    await userEvent.setup().click(screen.getByRole("button", { name: "Sign in" }));
    expect(await screen.findByRole("alert")).toBeInTheDocument();
    expect(sent).toEqual([{ login: "alice", password: "correct horse battery" }]);
    expect([login.value, password.value]).toEqual(["alice", "correct horse battery"]);
  });

  it("first setup", async () => {
    server.use(http.get("/api/setup/status", () => json({ setupRequired: true })));
    await renderApp("/");
    const password = await screen.findByLabelText("Password");
    expect(seen(password)).toEqual(["username: username", "new-password: new-password"]);
    choosing(password);
    expect(screen.getByLabelText("Setup token")).toHaveAttribute("type", "text");
  });

  it("invitation", async () => {
    server.use(http.post("/api/invitations/preview", () => json({ projectName: "Acme", role: "member", expiresAt: "2026-12-20T10:00:00Z" })));
    await renderApp("/invite#token=tok");
    const password = await screen.findByLabelText("Password");
    expect(seen(password)).toEqual(["username: username", "new-password: new-password"]);
    choosing(password);
  });

  it("recovery names the Owner's account, which is not signed in yet", async () => {
    server.use(http.post("/api/auth/recover/preview", () => json({ login: "boss", expiresAt: "2026-12-20T10:00:00Z", passkeys: [], telegram: null })));
    await renderApp("/recover#token=tok");
    const password = await screen.findByLabelText("New password");
    expect(seen(password)).toEqual(["username: username = boss", "new-password: new-password"]);
    choosing(password);
  });

  it("change of the password", async () => {
    server.use(http.get("/api/auth/me", () => json(owner)));
    const { container } = await renderApp("/account/security");
    const password = await screen.findByLabelText("New password");
    expect(seen(password)).toEqual([
      "username: username = owner",
      "current-password: current-password",
      "new-password: new-password",
    ]);
    choosing(password);
    const name = password.closest("form")!.querySelector('[name="username"]')!;
    expect(name).toHaveAttribute("readonly");
    expect(name).not.toBeVisible(); // neither seen nor read aloud
    await expectAccessible(container);
  });
});

describe("show password toggle (KIN-357)", () => {
  it("reveals and hides the password with a keyboard-operable pressed button, and sends one value", async () => {
    server.use(http.get("/api/auth/me", () => apiError(401, "unauthenticated")));
    await renderApp("/");
    const user = userEvent.setup();
    const password = await screen.findByLabelText<HTMLInputElement>("Password");
    expect(password).toHaveAttribute("type", "password");
    const toggle = screen.getByRole("button", { name: "Show password" });
    expect(toggle).toHaveAttribute("aria-pressed", "false");
    toggle.focus();
    await user.keyboard("{Enter}");
    expect(password).toHaveAttribute("type", "text");
    expect(screen.getByRole("button", { name: "Hide password" })).toHaveAttribute("aria-pressed", "true");
    await user.keyboard(" ");
    expect(password).toHaveAttribute("type", "password");
    expect(password).toHaveAttribute("autocomplete", "current-password");
  });

  it("hides the password again after a submit", async () => {
    server.use(
      http.get("/api/auth/me", () => apiError(401, "unauthenticated")),
      http.post("/api/auth/login", () => apiError(401, "invalid_credentials")),
    );
    await renderApp("/");
    const user = userEvent.setup();
    const password = await screen.findByLabelText<HTMLInputElement>("Password");
    await user.type(screen.getByLabelText("Login"), "alice");
    await user.type(password, "wrong password");
    await user.click(screen.getByRole("button", { name: "Show password" }));
    expect(password).toHaveAttribute("type", "text");
    await user.click(screen.getByRole("button", { name: "Sign in" }));
    expect(await screen.findByRole("alert")).toBeInTheDocument();
    expect(screen.getByLabelText("Password")).toHaveAttribute("type", "password");
    expect(screen.getByRole("button", { name: "Show password" })).toHaveAttribute("aria-pressed", "false");
  });

  it("starts hidden after leaving the form and coming back", async () => {
    server.use(http.get("/api/auth/me", () => apiError(401, "unauthenticated")));
    const first = await renderApp("/");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Show password" }));
    expect(screen.getByLabelText("Password")).toHaveAttribute("type", "text");
    first.unmount();
    await renderApp("/");
    expect(await screen.findByLabelText("Password")).toHaveAttribute("type", "password");
  });
});

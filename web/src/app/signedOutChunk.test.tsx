// KIN-605: the screens of a signed-out person are a chunk of their own. Its own file: a module, once loaded, stays loaded.
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it, vi } from "vitest";
import { json, owner, server } from "../test/msw";
import { renderApp } from "../test/render";

const loads = vi.hoisted(() => ({ signIn: 0 }));
vi.mock("../features/identity/LoginPage", async (importOriginal) => {
  loads.signIn++;
  return importOriginal();
});

describe("sign-in chunk (KIN-605)", () => {
  it("is not fetched by a signed-in person, and is once they sign out", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.post("/api/auth/logout", () => new Response(null, { status: 204 })),
    );
    await renderApp("/");
    const menu = await screen.findByRole("button", { name: "User menu: owner" });
    expect(loads.signIn).toBe(0);
    await userEvent.setup().click(menu);
    await userEvent.setup().click(screen.getByRole("button", { name: "Sign out" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Sign in" })).toHaveFocus();
    expect(loads.signIn).toBe(1);
  });
});

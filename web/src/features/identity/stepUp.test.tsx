import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it, vi } from "vitest";
import { ApiError } from "../../api/client";
import { apiError, json, server } from "../../test/msw";
import { expectAccessible, fill, renderWithI18n } from "../../test/render";
import { StepUpDialog } from "./StepUpDialog";
import { stepUpRequired } from "./stepUp";

const action = "Open a terminal on runner build-01";

function renderDialog(methods?: string[], locale: "en" | "ru" = "en") {
  const onGranted = vi.fn<() => void>();
  const onCancel = vi.fn<() => void>();
  const r = renderWithI18n(
    <StepUpDialog scope="terminal:r1" action={action} methods={methods} onGranted={onGranted} onCancel={onCancel} pollMs={20} />,
    locale,
  );
  return { onGranted, onCancel, r };
}

describe("step-up dialog", () => {
  it("confirms with the password", async () => {
    let body: unknown;
    server.use(
      http.post("/api/auth/step-up", async ({ request }) => {
        body = await request.json();
        return json({ status: "granted", scope: "terminal:r1", method: "password", expiresAt: "2026-12-07T10:05:00Z" });
      }),
    );
    const { onGranted, r } = renderDialog(["password", "telegram"]);
    const { container } = await r;
    const user = userEvent.setup();
    const dialog = await screen.findByRole("alertdialog", { name: "Confirm it’s you" });
    expect(dialog).toHaveAccessibleDescription(/Open a terminal on runner build-01/);
    await expectAccessible(container.ownerDocument.body);
    await fill(user, screen.getByLabelText("Your password"), "correct horse battery");
    await user.click(screen.getByRole("button", { name: "Confirm with password" }));
    await waitFor(() => expect(onGranted).toHaveBeenCalledOnce());
    expect(body).toEqual({ method: "password", scope: "terminal:r1", password: "correct horse battery" });
  });

  it("explains a wrong password next to the field", async () => {
    server.use(http.post("/api/auth/step-up", () => apiError(403, "invalid_password")));
    const { onGranted } = renderDialog(["password"]);
    const user = userEvent.setup();
    await fill(user, await screen.findByLabelText("Your password"), "nope");
    await user.click(screen.getByRole("button", { name: "Confirm with password" }));
    await waitFor(() => expect(screen.getByLabelText("Your password")).toHaveAccessibleDescription(/Wrong password/));
    expect(screen.getByLabelText("Your password")).toHaveValue("nope");
    expect(onGranted).not.toHaveBeenCalled();
    expect(screen.queryByRole("button", { name: /Telegram/ })).not.toBeInTheDocument();
  });

  it("waits for the Telegram confirmation", async () => {
    let polls = 0;
    let started: unknown;
    server.use(
      http.post("/api/auth/step-up", async ({ request }) => {
        started = await request.json();
        return json({ status: "pending", id: "c1", scope: "terminal:r1", method: "telegram", expiresAt: new Date(Date.now() + 120_000).toISOString() }, 202);
      }),
      http.get("/api/auth/step-up/c1", () => {
        polls++;
        return json({ status: polls < 2 ? "pending" : "granted", id: "c1", scope: "terminal:r1", method: "telegram", expiresAt: "2026-12-07T10:05:00Z" });
      }),
    );
    const { onGranted } = renderDialog(["telegram"], "ru");
    const user = userEvent.setup();
    expect(screen.queryByLabelText("Ваш пароль")).not.toBeInTheDocument(); // password-less account
    await user.click(await screen.findByRole("button", { name: "Отправить подтверждение в Telegram" }));
    expect(await screen.findByRole("status")).toHaveTextContent(/Нажмите «Подтвердить»/);
    await waitFor(() => expect(onGranted).toHaveBeenCalledOnce());
    expect(started).toEqual({ method: "telegram", scope: "terminal:r1", lang: "ru" });
  });

  it("offers a retry after a denial in Telegram", async () => {
    server.use(
      http.post("/api/auth/step-up", () =>
        json({ status: "pending", id: "c2", scope: "terminal:r1", method: "telegram", expiresAt: new Date(Date.now() + 120_000).toISOString() }, 202),
      ),
      http.get("/api/auth/step-up/c2", () => json({ status: "denied", id: "c2", scope: "terminal:r1", method: "telegram", expiresAt: "x" })),
    );
    const { onGranted } = renderDialog(["telegram"]);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Send confirmation to Telegram" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(/denied in Telegram/);
    expect(screen.getByRole("button", { name: "Send a new confirmation" })).toBeEnabled();
    expect(onGranted).not.toHaveBeenCalled();
  });

  it("fails closed with an explanation when no method is available", async () => {
    server.use(http.get("/api/auth/step-up", () => json({ methods: [] })));
    const { onCancel } = renderDialog();
    const user = userEvent.setup();
    expect(await screen.findByRole("alert")).toHaveTextContent(/Link Telegram on the Account page/);
    expect(screen.queryByRole("button", { name: /Confirm with/ })).not.toBeInTheDocument();
    await user.keyboard("{Escape}");
    expect(onCancel).toHaveBeenCalled();
  });
});

describe("stepUpRequired", () => {
  it("reads scope and methods from a 403 step_up_required error", () => {
    const e = new ApiError(403, "step_up_required", undefined, "confirm", { error: "step_up_required", scope: "terminal:r1", methods: ["telegram"] });
    expect(stepUpRequired(e)).toEqual({ scope: "terminal:r1", methods: ["telegram"] });
    expect(stepUpRequired(new ApiError(403, "forbidden"))).toBeNull();
  });
});

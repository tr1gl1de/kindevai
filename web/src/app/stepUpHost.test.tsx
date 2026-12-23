import { QueryClientProvider } from "@tanstack/react-query";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { useState } from "react";
import { describe, expect, it } from "vitest";
import { api } from "../api/client";
import { keys } from "../features/identity/api";
import { json, server } from "../test/msw";
import { expectAccessible, expectStatus, fill, renderWithI18n } from "../test/render";
import { errorMessage } from "../ui/errors";
import { NotifyProvider } from "../ui/notify";
import { useTranslation } from "react-i18next";
import { createQueryClient } from "./queryClient";
import { StepUpHost } from "./StepUpHost";

const required = (scope: string, tier = "dangerous", family = scope.split(":")[0], methods = ["password"]) =>
  json({ error: "step_up_required", message: "confirm this action first", scope, tier, family, methods }, 403);
const granted = (scope: string) => json({ status: "granted", scope, method: "password", expiresAt: "2026-12-16T10:05:00Z" });

/** A screen with buttons that send guarded requests and show what came back, as a feature would. */
function Actions({ paths }: { paths: string[] }) {
  const { t } = useTranslation();
  const [out, setOut] = useState<string[]>([]);
  const run = async () => {
    const answers = await Promise.all(
      paths.map((p) => api<{ ok: string }>("POST", p, { x: 1 }).then((r) => r.ok, (e: unknown) => errorMessage(t, e) || "(nothing)")),
    );
    setOut(answers);
  };
  return (
    <main>
      <button type="button" onClick={() => void run()}>
        Run
      </button>
      <ul aria-label="Results">{out.map((o, i) => <li key={i}>{o}</li>)}</ul>
    </main>
  );
}

function renderHost(paths: string[], locale: "en" | "ru" = "en") {
  const client = createQueryClient();
  client.setQueryData(keys.me, { id: "u1", login: "alice", role: "owner", mustChangePassword: false });
  return renderWithI18n(
    <QueryClientProvider client={client}>
      <NotifyProvider>
        <StepUpHost />
        <Actions paths={paths} />
      </NotifyProvider>
    </QueryClientProvider>,
    locale,
  );
}

async function results() {
  const list = screen.getByRole("list", { name: "Results" });
  await waitFor(() => expect(within(list).queryAllByRole("listitem").length).toBeGreaterThan(0));
  return within(list).getAllByRole("listitem").map((li) => li.textContent);
}

describe("global step-up prompt (KIN-442)", () => {
  it("asks once, names the action, and sends the original request again after the grant", async () => {
    let posts = 0;
    let stepUp: unknown;
    server.use(
      http.post("/api/runners/enrollment-tokens", () => (++posts === 1 ? required("enrollment_token:create") : json({ ok: "created" }))),
      http.post("/api/auth/step-up", async ({ request }) => ((stepUp = await request.json()), granted("enrollment_token:create"))),
    );
    renderHost(["/api/runners/enrollment-tokens"]);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Run" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Confirm it’s you" });
    expect(dialog).toHaveAccessibleDescription(/Creating a token that connects a machine is a sensitive action/);
    await expectAccessible(document.body);
    await fill(user, within(dialog).getByLabelText("Your password"), "correct horse battery");
    await user.click(within(dialog).getByRole("button", { name: "Confirm with password" }));
    expect(await results()).toEqual(["created"]);
    expect(posts).toBe(2);
    expect(stepUp).toEqual({ method: "password", scope: "enrollment_token:create", password: "correct horse battery" });
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
  });

  it("cancel sends nothing again and says calmly that nothing was changed", async () => {
    let posts = 0;
    server.use(http.post("/api/runners/r1/revoke", () => (posts++, required("runner_revoke:r1"))));
    renderHost(["/api/runners/r1/revoke"]);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Run" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Confirm it’s you" });
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await expectStatus("Not confirmed, so nothing was changed.");
    expect(await results()).toEqual(["(nothing)"]); // the feature shows no error of its own
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(posts).toBe(1);
  });

  it("a second refusal after the grant is an error, never another prompt or a third request", async () => {
    let posts = 0;
    let prompts = 0;
    server.use(
      http.post("/api/users", () => (posts++, required("user_create:new"))),
      http.post("/api/auth/step-up", () => (prompts++, granted("user_create:new"))),
    );
    renderHost(["/api/users"]);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Run" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Confirm it’s you" });
    await fill(user, within(dialog).getByLabelText("Your password"), "pw");
    await user.click(within(dialog).getByRole("button", { name: "Confirm with password" }));
    // KIN-442 review: not "link Telegram" (that is for an account without a way to confirm), but try again.
    expect(await results()).toEqual(["The confirmation did not go through. Please try again."]);
    expect(posts).toBe(2);
    expect(prompts).toBe(1);
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
  });

  it("one sensitive confirmation answers the approvals waiting behind it", async () => {
    const posts: Record<string, number> = {};
    let prompts = 0;
    const approve = (id: string) =>
      http.post(`/api/approvals/${id}/approve`, () => {
        posts[id] = (posts[id] ?? 0) + 1;
        return posts[id] === 1 ? required(`approval:${id}.h`, "sensitive") : json({ ok: id });
      });
    server.use(approve("a1"), approve("a2"), http.post("/api/auth/step-up", () => (prompts++, granted("approval:a1.h"))));
    renderHost(["/api/approvals/a1/approve", "/api/approvals/a2/approve"]);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Run" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Confirm it’s you" });
    expect(dialog).toHaveAccessibleDescription(/Approving a plan needs one more confirmation. For the next 5 minutes/);
    await fill(user, within(dialog).getByLabelText("Your password"), "pw");
    await user.click(within(dialog).getByRole("button", { name: "Confirm with password" }));
    expect(await results()).toEqual(["a1", "a2"]);
    expect(prompts).toBe(1);
  });

  /** Each guarded path answers 403 once, then ok; the step-up grants whatever it is asked for. */
  function guarded(paths: Record<string, [scope: string, tier: string, family: string]>) {
    const posts: Record<string, number> = {};
    let prompts = 0;
    server.use(
      ...Object.entries(paths).map(([path, [scope, tier, family]]) =>
        http.post(path, () => ((posts[path] = (posts[path] ?? 0) + 1) === 1 ? required(scope, tier, family) : json({ ok: scope }))),
      ),
      http.post("/api/auth/step-up", async ({ request }) => {
        prompts++;
        return granted(((await request.json()) as { scope: string }).scope);
      }),
    );
    return { prompts: () => prompts };
  }
  async function confirmEach(user: ReturnType<typeof userEvent.setup>, times: number) {
    for (let i = 0; i < times; i++) {
      const dialog = await screen.findByRole("alertdialog", { name: "Confirm it’s you" });
      await fill(user, within(dialog).getByLabelText("Your password"), "pw");
      await user.click(within(dialog).getByRole("button", { name: "Confirm with password" }));
      await waitFor(() => expect(dialog).not.toBeInTheDocument());
    }
  }

  it("two dangerous requests waiting together get a prompt each", async () => {
    const g = guarded({ "/api/runners/r1/revoke": ["runner_revoke:r1", "dangerous", "runner_revoke"], "/api/runners/r2/revoke": ["runner_revoke:r2", "dangerous", "runner_revoke"] });
    renderHost(["/api/runners/r1/revoke", "/api/runners/r2/revoke"]);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Run" }));
    await confirmEach(user, 2);
    expect(await results()).toEqual(["runner_revoke:r1", "runner_revoke:r2"]);
    expect(g.prompts()).toBe(2);
  });

  it("one sensitive confirmation answers its whole family, as the server does (risk policy and task autonomy)", async () => {
    const g = guarded({ "/api/projects/p1/risk-policy": ["risk_policy:p1", "sensitive", "autonomy"], "/api/tasks/t1/autonomy": ["autonomy_task:t1", "sensitive", "autonomy"] });
    renderHost(["/api/projects/p1/risk-policy", "/api/tasks/t1/autonomy"]);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Run" }));
    await confirmEach(user, 1);
    expect(await results()).toEqual(["risk_policy:p1", "autonomy_task:t1"]);
    expect(g.prompts()).toBe(1);
  });

  it("a sensitive confirmation does not answer another family", async () => {
    const g = guarded({ "/api/approvals/a1/approve": ["approval:a1.h", "sensitive", "approval"], "/api/projects/p1/risk-policy": ["risk_policy:p1", "sensitive", "autonomy"] });
    renderHost(["/api/approvals/a1/approve", "/api/projects/p1/risk-policy"]);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Run" }));
    await confirmEach(user, 2);
    expect(await results()).toEqual(["approval:a1.h", "risk_policy:p1"]);
    expect(g.prompts()).toBe(2);
  });

  it("speaks Russian", async () => {
    server.use(http.post("/api/x", () => required("member_role:p1.bob")));
    renderHost(["/api/x"], "ru");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Run" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Подтвердите, что это вы" });
    expect(dialog).toHaveAccessibleDescription(/Изменение участника проекта/);
    await user.keyboard("{Escape}");
    await expectStatus("Не подтверждено — ничего не изменилось.");
  });
});

import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type { Project, ReviewItem, ReviewRef, SecurityReview } from "../../api/types";
import { json, owner, server } from "../../test/msw";
import { expectAccessible, fill, renderApp } from "../../test/render";

const web: Project = { id: "p1", slug: "web", name: "Web", createdAt: "2026-11-24T10:00:00Z", myRole: "owner" };
const by = { type: "user" as const, id: "u1", label: "owner" };

const item = (type: ReviewItem["type"], id: string, label: string, state: ReviewItem["state"] = "active", extra: Partial<ReviewItem> = {}): ReviewItem => ({
  type,
  id,
  label,
  createdAt: "2026-12-07T10:00:00Z",
  creator: by,
  state,
  ...extra,
});

function serve(onRevoke: (items: ReviewRef[], call: number) => Response) {
  const queries: (string | null)[] = [];
  let active = new Set(["account:u2", "invitation:i1", "runner:r1"]);
  let calls = 0;
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/projects", () => json([web])),
    http.get("/api/audit/review", ({ request }) => {
      queries.push(new URL(request.url).searchParams.get("since"));
      const st = (k: string) => (active.has(k) ? "active" : "inactive");
      return json<SecurityReview>({
        since: "2026-12-01T09:00:00Z",
        items: [
          item("account", "u2", "mallory", st("account:u2")),
          item("invitation", "i1", "member", st("invitation:i1"), { projectId: "p1" }),
          item("enrollment_token", "t1", "", "inactive"),
          item("runner", "r1", "evil-box", st("runner:r1")),
        ],
        changes: [
          { id: 9, at: "2026-12-07T11:00:00Z", actor: by, kind: "user.password_reset", subject: "user:u3", details: { login: "bob" } },
        ],
        truncated: false,
      });
    }),
    http.post("/api/audit/review/revoke", async ({ request }) => {
      const { items } = (await request.json()) as { items: ReviewRef[] };
      calls++;
      const res = onRevoke(items, calls);
      if (res.status === 200) active = new Set([...active].filter((k) => !items.some((i) => `${i.type}:${i.id}` === k)));
      return res;
    }),
    http.post("/api/auth/step-up", () => json({ status: "granted", scope: "review:revoke_all", method: "password", expiresAt: "2026-12-08T10:05:00Z" })),
  );
  return { queries, calls: () => calls };
}

const ok = (items: ReviewRef[]) => json({ results: items.map((i) => ({ ...i, status: "revoked" })) });

describe("security review after recovery (KIN-199)", () => {
  it("lists what was created with its creator and state, and the other changes", async () => {
    serve(ok);
    const { container } = await renderApp("/audit/review");
    expect(await screen.findByRole("heading", { level: 1, name: /Review changes since/ })).toBeInTheDocument();
    const table = await screen.findByRole("table", { name: "Created in this period" });
    const rows = within(table).getAllByRole("row");
    expect(rows[1]).toHaveTextContent("Account");
    expect(rows[1]).toHaveTextContent("mallory");
    expect(rows[1]).toHaveTextContent("owner");
    expect(rows[1]).toHaveTextContent("Active");
    expect(rows[2]).toHaveTextContent("role member");
    expect(rows[2]).toHaveTextContent("Web");
    expect(rows[3]).toHaveTextContent("Machine connection token");
    expect(rows[3]).toHaveTextContent("Revoked or no longer valid");
    expect(within(rows[3]!).queryByRole("button")).not.toBeInTheDocument();
    expect(screen.getByText("3 items still grant access.")).toBeInTheDocument();
    const changes = screen.getByRole("table", { name: "Other security changes" });
    expect(changes).toHaveTextContent("bob");
    expect(screen.getByRole("link", { name: "Open the audit log" })).toHaveAttribute("href", "/audit");
    await expectAccessible(container);
  });

  it("disables one account after a confirmation that names it", async () => {
    const posted: ReviewRef[][] = [];
    serve((items) => {
      posted.push(items);
      return ok(items);
    });
    await renderApp("/audit/review");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Disable: Account mallory" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Revoke Account mallory?" });
    expect(dialog).toHaveTextContent("all its sessions end");
    await user.click(within(dialog).getByRole("button", { name: "Disable" }));
    expect(await screen.findByText("2 items still grant access.")).toBeInTheDocument();
    expect(posted).toEqual([[{ type: "account", id: "u2" }]]);
  });

  it("KIN-635: does not announce that nothing was revoked when every revocation failed", async () => {
    serve((items) => json({ results: items.map((i) => ({ ...i, status: "failed" })) }));
    await renderApp("/audit/review");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Disable: Account mallory" }));
    await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Disable" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("1 item could not be revoked.");
    // The toasts are a lazy chunk: time for one to show up, were there one.
    await expect(screen.findByText("0 items revoked.", {}, { timeout: 1500 })).rejects.toThrow("Unable to find");
  });

  it("revokes everything active after a step-up", async () => {
    const s = serve((items, call) =>
      call === 1 ? json({ error: "step_up_required", message: "confirm", scope: "review:revoke_all", methods: ["password"] }, 403) : ok(items),
    );
    await renderApp("/audit/review");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Revoke all 3 items" }));
    const confirm = await screen.findByRole("alertdialog", { name: "Revoke all 3 items?" });
    await user.click(within(confirm).getByRole("button", { name: "Revoke all 3 items" }));
    const stepUp = await screen.findByRole("alertdialog", { name: "Confirm it’s you" });
    expect(stepUp).toHaveAccessibleDescription(/Revoking items from the security review is a sensitive action/);
    await fill(user, screen.getByLabelText("Your password"), "a brand new owner secret");
    await user.click(screen.getByRole("button", { name: "Confirm with password" }));
    await waitFor(() => expect(s.calls()).toBe(2));
    expect(await screen.findByText("Nothing created in this period still grants access.")).toBeInTheDocument();
  });

  it("reviews a chosen period, in Russian too", async () => {
    const s = serve(ok);
    await renderApp("/audit/review", "ru");
    const user = userEvent.setup();
    expect(await screen.findByRole("heading", { level: 1, name: /Изменения с/ })).toBeInTheDocument();
    await user.selectOptions(screen.getByLabelText("Показать изменения за"), "Последние 24 часа");
    await user.click(screen.getByRole("button", { name: "Показать изменения" }));
    await waitFor(() => expect(s.queries.at(-1)).toMatch(/^\d{4}-\d{2}-\d{2}T/));
    expect(s.queries[0]).toBeNull(); // the first visit asks for the server's default
  });
});

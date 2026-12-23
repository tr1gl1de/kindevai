// KIN-266: "Add machine" — the ready install command, the one-time token beside it, the live status and the approval.
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it, vi } from "vitest";
import type { EnrollmentToken, Project, Runner, RunnerInstall } from "../../api/types";
import { primaryOverflow } from "../../test/hierarchy";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, renderApp } from "../../test/render";

const FP = "SHA256:WdYR/VIHb2knhxnmd3MKU6WpNAryvOmk4PylABREeIs";
const project: Project = { id: "p1", slug: "alpha", name: "Alpha", createdAt: "2026-11-24T10:00:00Z", myRole: "owner" };
const release: RunnerInstall = { server: "https://kindevai.example.com", version: "v1.4.0", ciWorkloads: true };
const dev: RunnerInstall = { server: "", version: "", ciWorkloads: false };
const enrolled: Runner = {
  id: "r1", status: "pending", fingerprint: FP, publicKey: "k", hostname: "build-box", os: "linux", arch: "amd64", version: "1.4.0",
  enrolledAt: "2026-11-24T10:01:00Z", approvedAt: null, disabledAt: null, revokedAt: null, lastSeenAt: null, projects: [],
  availability: "never_connected", lastHeartbeatAt: null, capabilities: null,
};

/** A Control Plane without runners: tokens are numbered, and the test moves them and the runner on. */
function controlPlane(install: RunnerInstall) {
  const state = { tokens: [] as EnrollmentToken[], runner: null as Runner | null, approved: undefined as unknown };
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/projects", () => json([project])),
    http.get("/api/provisioning/jobs", () => json({ jobs: [] })),
    http.get("/api/runners", () => json(state.runner ? [state.runner] : [])),
    http.get("/api/runners/r1", () => (state.runner ? json(state.runner) : apiError(404, "not_found"))),
    http.get("/api/runners/enrollment-tokens", () => json(state.tokens)),
    http.post("/api/runners/enrollment-tokens", () => {
      const n = state.tokens.length + 1;
      const tok: EnrollmentToken = { id: `t${n}`, state: "pending", createdAt: "2026-11-24T10:00:00Z", expiresAt: "2026-11-24T10:10:00Z" };
      state.tokens = [tok, ...state.tokens];
      return json({ enrollmentToken: tok, token: `secret-token-${n}`, install }, 201);
    }),
    http.post("/api/runners/r1/approve", async ({ request }) => {
      state.approved = await request.json();
      state.runner = { ...state.runner!, status: "approved", projects: [{ id: "p1", name: "Alpha" }] };
      return json(state.runner);
    }),
  );
  return state;
}

async function open(route = "/machines") {
  const view = await renderApp(route);
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "Add machine" }));
  const dialog = await screen.findByRole("dialog", { name: "Add machine" });
  await within(dialog).findByText("secret-token-1");
  return { ...view, user, dialog };
}

const command = (dialog: HTMLElement) => within(dialog).getByText(/^curl /).textContent;
const poll = { timeout: 8000 };

describe("add machine", () => {
  it("shows one ready command with the panel's address and pinned release, and the token apart from it", async () => {
    const cp = controlPlane(release);
    const { dialog, user, client } = await open();
    expect(command(dialog)).toBe(
      "curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- runner --server https://kindevai.example.com --version v1.4.0",
    );
    expect(within(dialog).getByText(/Paste it when the installer asks/)).toBeInTheDocument();
    expect(within(dialog).queryByText(/development build/)).not.toBeInTheDocument();
    expect(within(dialog).queryByRole("note")).not.toBeInTheDocument(); // a public HTTPS address needs no notice
    expect(within(dialog).getByRole("link", { name: "Connect over SSH" })).toHaveAttribute("href", "/machines/add");
    expect(within(dialog).getByText("Waiting for the machine…")).toBeInTheDocument();
    expect(cp.tokens).toHaveLength(1); // one token per opening
    expect(JSON.stringify(client.getMutationCache().getAll().map((m) => m.state.data))).not.toContain("secret-token");
    expect(primaryOverflow(document.body)).toEqual([]);
    await expectAccessible(document.body);

    // The result of copying is announced inside the modal: the rest of the page is inert.
    const write = vi.spyOn(navigator.clipboard, "writeText");
    await user.click(within(dialog).getByRole("button", { name: "Copy command" }));
    await waitFor(() => expect(within(dialog.parentElement!).getAllByRole("status").some((s) => s.textContent?.endsWith("Copied to the clipboard."))).toBe(true));
    expect(write).toHaveBeenLastCalledWith(command(dialog));
    await user.click(within(dialog).getByRole("button", { name: "Copy token" }));
    await waitFor(() => expect(write).toHaveBeenLastCalledWith("secret-token-1"));
  });

  it("changes the command with the options", async () => {
    controlPlane(release);
    const { dialog, user } = await open();
    await user.click(within(dialog).getByText("Other system or options"));
    await user.click(within(dialog).getByRole("radio", { name: "System service (sudo)" }));
    expect(command(dialog)).toContain("| sudo sh -s -- runner");
    await user.click(within(dialog).getByRole("radio", { name: "Current user" }));
    expect(command(dialog)).not.toContain("sudo");
    await user.click(within(dialog).getByRole("checkbox", { name: "Also run GitHub Actions runners" }));
    expect(command(dialog)).toMatch(/sudo sh .* --ci-workloads$/);
    expect(within(dialog).getByRole("radio", { name: "System service (sudo)" })).toBeChecked();
    expect(within(dialog).getByRole("radio", { name: "Current user" })).toBeDisabled();
    await user.click(within(dialog).getByRole("radio", { name: "macOS" }));
    expect(command(dialog)).not.toMatch(/sudo|--ci-workloads/);
    expect(within(dialog).queryByRole("checkbox", { name: "Also run GitHub Actions runners" })).not.toBeInTheDocument();
  });

  it("a development build without a public URL: the browser's address, its limits and no newer options", async () => {
    controlPlane(dev);
    const { dialog, user } = await open();
    expect(command(dialog)).toMatch(/runner --server http:\/\/localhost:3000$/);
    expect(within(dialog).getByText(/development build/)).toHaveTextContent("may be older than this panel");
    const note = within(dialog).getByRole("note");
    expect(note).toHaveTextContent("only on the machine where Kindevai runs");
    expect(within(note).getByRole("link")).toHaveAttribute("href", "https://tr1gl1de.github.io/kindevai/installation/#start");
    await user.click(within(dialog).getByText("Other system or options"));
    expect(within(dialog).queryByRole("checkbox", { name: "Also run GitHub Actions runners" })).not.toBeInTheDocument();
  });

  it("warns that plain HTTP to another machine is refused", async () => {
    controlPlane({ ...dev, server: "http://192.168.1.5:8080" });
    const { dialog } = await open();
    expect(within(dialog).getByRole("note")).toHaveTextContent("does not connect over plain HTTP");
    expect(within(dialog).getByRole("button", { name: "Copy command" })).toBeEnabled(); // a notice, not a block
  });

  it("follows the machine from waiting to approval to online", async () => {
    const cp = controlPlane(release);
    const { dialog, user } = await open();
    cp.runner = enrolled;
    cp.tokens = [{ ...cp.tokens[0]!, state: "used", runnerId: "r1" }];
    expect(await within(dialog).findByText("build-box is registered. Approve it to let it work.", undefined, poll)).toBeInTheDocument();
    expect(within(dialog).queryByText("secret-token-1")).not.toBeInTheDocument();
    expect(within(dialog).getByText("Linux (amd64)")).toBeInTheDocument();
    expect(within(dialog).getByText("1.4.0")).toBeInTheDocument();
    expect(within(dialog).getByText(FP)).toBeInTheDocument();
    await expectAccessible(document.body);

    await user.click(await within(dialog).findByRole("checkbox", { name: "Alpha" }));
    await user.click(within(dialog).getByRole("button", { name: "Approve machine" }));
    expect(await within(dialog).findByText("build-box is approved. Waiting for it to come online…")).toBeInTheDocument();
    expect(cp.approved).toEqual({ projectIds: ["p1"] });

    const claude = { name: "claude", installed: true, version: "2.0.1", login: "signed_in" as const, reportedAt: null, signIn: null, installable: true, install: null };
    cp.runner = { ...cp.runner!, availability: "online", clis: [claude] };
    expect(await within(dialog).findByText("build-box is online and ready for work.", undefined, poll)).toBeInTheDocument();
    // KIN-571: the IPv4 check is optional, so adding a machine asks nothing about it.
    expect(await within(dialog).findByRole("region", { name: "AI programs" })).toBeInTheDocument();
    expect(within(dialog).queryByRole("region", { name: "Public IPv4 for AI programs" })).not.toBeInTheDocument();
    expect(within(dialog).getByRole("link", { name: "Open machine" })).toHaveAttribute("href", "/machines/r1");
    await user.click(within(dialog).getByRole("button", { name: "Done" }));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(within(screen.getByRole("main")).getByRole("link", { name: "build-box" })).toBeInTheDocument(); // the list behind it is fresh
  }, 30_000);

  it("replaces an expired token in place", async () => {
    const cp = controlPlane(release);
    const { dialog, user } = await open();
    cp.tokens = [{ ...cp.tokens[0]!, state: "expired" }];
    const renew = await within(dialog).findByRole("button", { name: "Create a new token" }, poll);
    expect(within(dialog).queryByText("secret-token-1")).not.toBeInTheDocument();
    expect(primaryOverflow(document.body)).toEqual([]);
    await user.click(renew);
    expect(await within(dialog).findByText("secret-token-2")).toBeInTheDocument();
    expect(within(dialog).getByRole("heading", { name: "One-time token" })).toHaveFocus(); // the pressed button is gone
    expect(within(dialog).queryByRole("button", { name: "Create a new token" })).not.toBeInTheDocument();
  });

  it("says why no token could be made and tries again", async () => {
    controlPlane(release);
    server.use(http.post("/api/runners/enrollment-tokens", () => apiError(500, "internal"), { once: true }));
    await renderApp("/machines");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Add machine" }));
    await user.click(await screen.findByRole("button", { name: "Try again" }));
    expect(await screen.findByText("secret-token-1")).toBeInTheDocument();
  });

  it("opens from the empty state, starts on its title and closes with Escape", async () => {
    controlPlane(release);
    const { dialog, user } = await open("/machines");
    expect(within(dialog).getByRole("heading", { level: 2, name: "Add machine" })).toHaveFocus();
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Add machine" })).toHaveFocus();
  });

  it("works in Russian", async () => {
    controlPlane(dev);
    await renderApp("/machines", "ru");
    await userEvent.setup().click(await screen.findByRole("button", { name: "Добавить машину" }));
    const dialog = await screen.findByRole("dialog", { name: "Добавить машину" });
    expect(await within(dialog).findByText(/Вставьте его, когда установщик попросит/)).toBeInTheDocument();
    expect(within(within(dialog).getByRole("note")).getByRole("link")).toHaveAttribute("href", expect.stringContaining("/kindevai/ru/"));
    await expectAccessible(document.body);
  });
});

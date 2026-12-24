import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type { CLIInstall, CLIStatus, Runner } from "../../api/types";
import { json, owner, server } from "../../test/msw";
import { expectAccessible, fill, renderApp } from "../../test/render";
import { cliState } from "./CliSetup";

// KIN-290: the AI CLIs of a runner — installed, signed in, the next step — and "Install" (Owner, confirmation, step-up).
const claude: CLIStatus = {
  name: "claude", installed: true, version: "2.1.332 (Claude Code)", login: "signed_in", reportedAt: "2026-12-12T10:00:00Z", signIn: null,
  outsidePath: false, managed: false, installable: false, install: null,
};
const codexMissing: CLIStatus = {
  ...claude, name: "codex", installed: false, version: "", login: "unknown", installable: true,
  install: { exact: true, command: "~/.local/bin/ai-runner cli-install codex" },
};
const codexSignedOut: CLIStatus = {
  ...claude, name: "codex", version: "codex-cli 0.177.3", login: "signed_out", managed: true, installable: true,
  signIn: { exact: true, options: [
    { method: "api_key", commands: ["printenv OPENAI_API_KEY | ~/.local/bin/ai-runner cli-login codex -- --with-api-key"] },
    { method: "device_code", commands: ["~/.local/bin/ai-runner cli-login codex -- --device-auth"] },
  ] },
};
const installing: CLIInstall = {
  requestId: "q1", cli: "codex", phase: "downloading", percent: 42, version: "0.177.3", code: "", requestedAt: "2026-12-12T10:00:00Z", finishedAt: null,
};
const base: Runner = {
  id: "r1", status: "approved", fingerprint: "SHA256:runner", publicKey: "k", hostname: "build-01", os: "linux", arch: "amd64",
  version: "1.5.0", enrolledAt: "2026-11-24T10:00:00Z", approvedAt: "2026-11-24T10:05:00Z", disabledAt: null, revokedAt: null,
  lastSeenAt: "2026-12-12T10:00:00Z", projects: [], availability: "online", lastHeartbeatAt: "2026-12-12T10:00:00Z", capabilities: null,
  clis: [claude, codexMissing], cliInstall: null,
};

/** Serves the runner, which a test changes through the returned object. */
function serve(r: Partial<Runner>) {
  const cur = { runner: { ...base, ...r } };
  server.use(
    http.get("/api/auth/me", () => json(owner)),
    http.get("/api/projects", () => json([])),
    http.get("/api/runners/r1", () => json(cur.runner)),
  );
  return cur;
}

const card = (name = "AI programs") => screen.findByRole("region", { name });

describe("the AI CLIs of a runner (KIN-290)", () => {
  it("names each state", () => {
    expect(cliState(claude)).toBe("ready");
    expect(cliState({ ...claude, login: "signed_out" })).toBe("sign_in");
    expect(cliState({ ...claude, login: "unknown" })).toBe("login_unknown");
    expect(cliState(codexMissing)).toBe("missing");
    expect(cliState({ ...codexMissing, outsidePath: true })).toBe("outside");
    expect(cliState({ ...codexMissing, installed: null })).toBe("unknown");
  });

  it("shows what is installed and installs a missing one after a confirmation and a step-up, with its progress", async () => {
    const cur = serve({});
    let posts = 0;
    server.use(
      http.post("/api/runners/r1/clis/codex/install", () => {
        if (++posts === 1) return json({ error: "step_up_required", message: "confirm", scope: "cli_install:r1", methods: ["password"] }, 403);
        cur.runner = { ...cur.runner, cliInstall: installing };
        return json({ ...installing, phase: "queued", percent: 0 }, 202);
      }),
      http.post("/api/auth/step-up", () => json({ status: "granted", scope: "cli_install:r1", method: "password", expiresAt: "2026-12-12T10:05:00Z" })),
    );
    const { container } = await renderApp("/machines/r1");
    const c = await card();
    expect(within(c).getByRole("heading", { name: "Claude Code" }).parentElement).toHaveTextContent("Claude Code2.1.332Ready");
    expect(within(c).getByRole("heading", { name: "Codex" }).parentElement).toHaveTextContent("Not installed");
    expect(within(c).queryByRole("button", { name: /Claude Code/ })).not.toBeInTheDocument(); // the owner's own: nothing to change
    expect(within(c).getByText("~/.local/bin/ai-runner cli-install codex")).toBeInTheDocument();
    await expectAccessible(container);

    const user = userEvent.setup();
    const button = within(c).getByRole("button", { name: "Install Codex" });
    expect(button).toHaveAccessibleDescription(/official package and checks its signature/);
    await user.click(button);
    const confirm = await screen.findByRole("alertdialog", { name: "Install Codex on build-01?" });
    expect(confirm).toHaveAccessibleDescription(/without root/);
    await user.click(within(confirm).getByRole("button", { name: "Install" }));
    expect(await screen.findByRole("alertdialog", { name: "Confirm it’s you" })).toHaveAccessibleDescription(/Installing an AI program on a machine/);
    await fill(user, screen.getByLabelText("Your password"), "correct horse battery");
    await user.click(screen.getByRole("button", { name: "Confirm with password" }));
    expect(await within(c).findByText("Codex: downloading…")).toBeInTheDocument();
    expect(within(c).getByRole("progressbar", { name: "Codex 0.177.3" })).toHaveAttribute("value", "42");
    expect(within(c).getByRole("button", { name: "Install Codex" })).toBeDisabled(); // one at a time
    expect(posts).toBe(2);

    // The outcome arrives by itself, with the next step.
    cur.runner = { ...cur.runner, clis: [claude, codexSignedOut], cliInstall: { ...installing, phase: "installed", percent: 0, finishedAt: "2026-12-12T10:01:00Z" } };
    expect(await within(c).findByText("Codex 0.177.3 is installed.")).toBeInTheDocument();
    expect(within(c).getByText("Sign-in needed")).toBeInTheDocument();
    expect(within(c).getByText(/cli-login codex -- --device-auth/)).toBeInTheDocument();
    expect(within(c).getByRole("button", { name: "Update Codex" })).toBeEnabled();
    await expectAccessible(container);
  });

  it("explains a failed install and lets one try again, in Russian too", async () => {
    serve({ cliInstall: { ...installing, phase: "failed", code: "proxy", finishedAt: "2026-12-12T10:01:00Z" } });
    await renderApp("/machines/r1", "ru");
    const c = await card("Программы ИИ");
    expect(within(c).getByText(/Codex не установлен, ничего не изменилось/)).toHaveTextContent("Прокси сетевого профиля не пропустил загрузку");
    expect(within(c).getByRole("button", { name: "Установить Codex" })).toBeEnabled();
  });

  it("explains a refusal", async () => {
    serve({});
    server.use(http.post("/api/runners/r1/clis/codex/install", () => json({ error: "cli_install_running", message: "running" }, 409)));
    await renderApp("/machines/r1");
    const user = userEvent.setup();
    await user.click(within(await card()).getByRole("button", { name: "Install Codex" }));
    await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Install" }));
    expect(await screen.findByText(/An installation on this machine is still running/)).toBeInTheDocument();
  });

  it("offers only the manual command where the runner does not install", async () => {
    serve({ clis: [claude, { ...codexMissing, installable: false, install: { exact: false, command: "npm install -g @openai/codex" } }] });
    await renderApp("/machines/r1");
    const c = await card();
    expect(within(c).queryByRole("button", { name: "Install Codex" })).not.toBeInTheDocument();
    expect(within(c).getByText(/cannot be installed on this machine from the panel/)).toBeInTheDocument();
    expect(within(c).getByText("npm install -g @openai/codex")).toBeInTheDocument();
    expect(within(c).getByText(/as the user of the Kindevai service/)).toBeInTheDocument();
  });

  it("says how to make an installed CLI visible to the service", async () => {
    serve({ clis: [claude, { ...codexMissing, outsidePath: true }] });
    await renderApp("/machines/r1");
    const c = await card();
    expect(within(c).getByText("Kindevai does not see it")).toBeInTheDocument();
    expect(within(c).getByRole("link", { name: "How to add it" })).toHaveAttribute("href", "https://tr1gl1de.github.io/kindevai/runners-reference/#cli-path");
    expect(within(c).getByRole("button", { name: "Install a separate copy" })).toBeEnabled();
  });

  it("KIN-635: says why an installed CLI cannot be updated while the machine is offline", async () => {
    serve({ availability: "unreachable", clis: [claude, { ...codexSignedOut }] });
    await renderApp("/machines/r1");
    const button = within(await card()).getByRole("button", { name: "Update Codex" });
    await waitFor(() => expect(button).toBeDisabled());
    expect(button).toHaveAccessibleDescription("Available when the machine is online.");
  });

  it("waits for an offline runner", async () => {
    serve({ availability: "unreachable" });
    await renderApp("/machines/r1");
    const button = within(await card()).getByRole("button", { name: "Install Codex" });
    await waitFor(() => expect(button).toBeDisabled());
    expect(button).toHaveAccessibleDescription("Available when the machine is online.");
  });
});

import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import { apiError, json, owner, server } from "../test/msw";
import { expectAccessible, expectStatus, fill, renderApp } from "../test/render";

function signedIn() {
  server.use(http.get("/api/auth/me", () => json(owner)));
}

describe("first-run setup", () => {
  it("shows the wizard, validates, creates the owner and signs in", async () => {
    let setupBody: unknown;
    let signedInNow = false;
    server.use(
      http.get("/api/setup/status", () => json({ setupRequired: !signedInNow })),
      http.post("/api/setup", async ({ request }) => {
        setupBody = await request.json();
        return json({ login: "owner" }, 201);
      }),
      http.post("/api/auth/login", () => {
        signedInNow = true;
        return json({ user: owner });
      }),
      http.get("/api/auth/me", () => (signedInNow ? json(owner) : apiError(401, "unauthenticated"))),
    );
    const { container } = await renderApp("/");
    const user = userEvent.setup();
    expect(await screen.findByRole("heading", { level: 1, name: "Set up Kindevai" })).toBeInTheDocument();
    expect(within(screen.getByRole("banner")).getByRole("img", { name: "Kindevai" })).toBeInTheDocument();
    await expectAccessible(container);

    await fill(user, screen.getByLabelText("Setup token"), "tok");
    await fill(user, screen.getByLabelText("Owner login"), "owner");
    await fill(user, screen.getByLabelText("Password"), "short");
    await fill(user, screen.getByLabelText("Repeat password"), "different");
    await fill(user, screen.getByLabelText("Platform name"), "Acme AI");
    await user.click(screen.getByRole("button", { name: "Create Owner and finish setup" }));
    const pw = screen.getByLabelText("Password");
    expect(pw).toHaveAttribute("aria-invalid", "true");
    expect(pw).toHaveFocus();
    expect(screen.getByLabelText("Repeat password")).toHaveAccessibleDescription(/do not match/i);
    expect(screen.getByRole("alert")).toHaveTextContent(/fix 2 fields/i);

    await user.clear(pw);
    await fill(user, pw, "correct horse battery");
    await user.clear(screen.getByLabelText("Repeat password"));
    await fill(user, screen.getByLabelText("Repeat password"), "correct horse battery");
    await user.click(screen.getByRole("button", { name: "Create Owner and finish setup" }));

    // KIN-146: the Owner continues with the guided setup.
    expect(await screen.findByRole("heading", { level: 1, name: "Let's run your first task" })).toBeInTheDocument();
    expect(within(screen.getByRole("banner")).getByRole("img", { name: "Kindevai" })).toBeInTheDocument();
    expect(setupBody).toEqual({ token: "tok", login: "owner", password: "correct horse battery", platformName: "Acme AI" });
  });

  it("explains an invalid setup token and keeps the form", async () => {
    server.use(
      http.get("/api/setup/status", () => json({ setupRequired: true })),
      http.post("/api/setup", () => apiError(401, "invalid_setup_token")),
    );
    await renderApp("/");
    const user = userEvent.setup();
    await fill(user, await screen.findByLabelText("Setup token"), "bad");
    await fill(user, screen.getByLabelText("Owner login"), "owner");
    await fill(user, screen.getByLabelText("Password"), "correct horse battery");
    await fill(user, screen.getByLabelText("Repeat password"), "correct horse battery");
    await fill(user, screen.getByLabelText("Platform name"), "Acme");
    await user.click(screen.getByRole("button", { name: "Create Owner and finish setup" }));
    const token = await screen.findByLabelText("Setup token");
    await waitFor(() => expect(token).toHaveAccessibleDescription(/setup token is invalid or expired/i));
    expect(token).toHaveAttribute("aria-invalid", "true");
    expect(token).toHaveFocus();
    expect(screen.getByRole("alert")).toHaveTextContent(/fix 1 field/i);
    expect(screen.getByLabelText("Owner login")).toHaveValue("owner");
  });
});

describe("sign in", () => {
  it("shows a uniform error for wrong credentials, then signs in", async () => {
    let ok = false;
    server.use(
      http.post("/api/auth/login", async ({ request }) => {
        const body = (await request.json()) as { password: string };
        if (body.password !== "correct horse battery") return apiError(401, "invalid_credentials");
        ok = true;
        return json({ user: owner });
      }),
      http.get("/api/auth/me", () => (ok ? json(owner) : apiError(401, "unauthenticated"))),
    );
    const { container } = await renderApp("/projects");
    const user = userEvent.setup();
    expect(await screen.findByRole("heading", { level: 1, name: "Sign in" })).toBeInTheDocument();
    await expectAccessible(container);
    await fill(user, screen.getByLabelText("Login"), "owner");
    await fill(user, screen.getByLabelText("Password"), "nope");
    await user.click(screen.getByRole("button", { name: "Sign in" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Wrong login or password.");
    expect(screen.getByLabelText("Login")).toHaveValue("owner");
    await user.clear(screen.getByLabelText("Password"));
    await fill(user, screen.getByLabelText("Password"), "correct horse battery");
    await user.click(screen.getByRole("button", { name: "Sign in" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Projects" })).toBeInTheDocument();
  });

  it("tells the user to wait when rate limited", async () => {
    server.use(http.post("/api/auth/login", () => apiError(429, "rate_limited")));
    await renderApp("/");
    const user = userEvent.setup();
    await fill(user, await screen.findByLabelText("Login"), "owner");
    await fill(user, screen.getByLabelText("Password"), "whatever-123");
    await user.click(screen.getByRole("button", { name: "Sign in" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(/too many attempts/i);
  });

  it("works in Russian", async () => {
    await renderApp("/", "ru");
    expect(await screen.findByRole("heading", { level: 1, name: "Вход" })).toBeInTheDocument();
    expect(screen.getByLabelText("Логин")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Войти" })).toBeInTheDocument();
  });
});

describe("app shell", () => {
  it("has landmarks, a skip link, the user menu and signs out", async () => {
    signedIn();
    let out = false;
    server.use(
      http.post("/api/auth/logout", () => {
        out = true;
        return new Response(null, { status: 204 });
      }),
      http.get("/api/auth/me", () => (out ? apiError(401, "unauthenticated") : json(owner))),
    );
    const { container } = await renderApp("/");
    expect(await screen.findByRole("heading", { level: 1, name: "Overview" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Skip to content" })).toHaveAttribute("href", "#main");
    const nav = screen.getByRole("navigation", { name: "Main" });
    expect(within(nav).getByRole("link", { name: "Tasks" })).toBeInTheDocument();
    expect(within(screen.getByRole("banner")).getByText("owner")).toBeInTheDocument();
    // Nothing is set up yet: the overview says so instead of pretending to be ready.
    expect(await screen.findByRole("region", { name: "No projects yet" })).toBeInTheDocument();
    expect(await screen.findByText("GitHub")).toBeInTheDocument(); // integrations show their real (missing) status
    await expectAccessible(container);
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "User menu: owner" }));
    await user.click(screen.getByRole("button", { name: "Sign out" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Sign in" })).toBeInTheDocument();
  });

  it("shows an error state with retry when the server is unreachable", async () => {
    let fail = true;
    server.use(http.get("/api/setup/status", () => (fail ? apiError(500, "internal") : json({ setupRequired: false }))));
    await renderApp("/");
    expect(await screen.findByRole("alert")).toHaveTextContent(/cannot reach the Kindevai server/i);
    fail = false;
    await userEvent.setup().click(screen.getByRole("button", { name: "Try again" }));
    await waitFor(() => expect(screen.getByRole("heading", { level: 1, name: "Sign in" })).toBeInTheDocument());
  });
});

describe("session handling", () => {
  it("returns to sign-in when the session expires", async () => {
    signedIn();
    server.use(http.get("/api/projects", () => apiError(401, "unauthenticated")));
    await renderApp("/projects");
    expect(await screen.findByRole("heading", { level: 1, name: "Sign in" })).toBeInTheDocument();
  });

  it("does not show the previous user's data after switching accounts", async () => {
    let current: typeof owner | null = owner;
    let projectsFor = "owner";
    server.use(
      http.get("/api/auth/me", () => (current ? json(current) : apiError(401, "unauthenticated"))),
      http.post("/api/auth/logout", () => {
        current = null;
        return new Response(null, { status: 204 });
      }),
      http.post("/api/auth/login", () => {
        current = { id: "u2", login: "bob", role: "user", mustChangePassword: false };
        projectsFor = "bob";
        return json({ user: current });
      }),
      http.get("/api/projects", async () => {
        if (projectsFor === "bob") {
          await new Promise((r) => setTimeout(r, 50));
          return json([]);
        }
        return json([{ id: "p1", slug: "web", name: "Secret Web", myRole: "owner", createdAt: "2026-11-24T00:00:00Z" }]);
      }),
    );
    await renderApp("/projects");
    const user = userEvent.setup();
    expect(await screen.findByRole("link", { name: "Secret Web" })).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "User menu: owner" }));
    await user.click(screen.getByRole("button", { name: "Sign out" }));
    await fill(user, await screen.findByLabelText("Login"), "bob");
    await fill(user, screen.getByLabelText("Password"), "bob-password-1");
    await user.click(screen.getByRole("button", { name: "Sign in" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Projects" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Secret Web" })).not.toBeInTheDocument();
    expect(await screen.findByText("No projects yet")).toBeInTheDocument();
  });

  it("explains when the owner was created but signing in failed", async () => {
    let created = false;
    server.use(
      http.get("/api/setup/status", () => json({ setupRequired: !created })),
      http.post("/api/setup", () => {
        created = true;
        return json({ login: "owner" }, 201);
      }),
      http.post("/api/auth/login", () => apiError(429, "rate_limited")),
    );
    await renderApp("/");
    const user = userEvent.setup();
    await fill(user, await screen.findByLabelText("Setup token"), "tok");
    await fill(user, screen.getByLabelText("Owner login"), "owner");
    await fill(user, screen.getByLabelText("Password"), "correct horse battery");
    await fill(user, screen.getByLabelText("Repeat password"), "correct horse battery");
    await fill(user, screen.getByLabelText("Platform name"), "Acme");
    await user.click(screen.getByRole("button", { name: "Create Owner and finish setup" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Sign in" })).toBeInTheDocument();
    await expectStatus(/owner account was created/i);
  });
});

describe("overview", () => {
  it("shows an error with retry when the dashboard cannot be loaded", async () => {
    signedIn();
    server.use(http.get("/api/overview", () => apiError(500, "internal")));
    await renderApp("/");
    expect(await screen.findByRole("alert")).toHaveTextContent(/went wrong on the server/i);
    expect(screen.getByRole("button", { name: "Try again" })).toBeInTheDocument();
  });
});

// KIN-203: the session probe answers a signed-out visitor with 200, so the sign-in page makes no failed request
// (the browser would log "401 (Unauthorized)" in the console). /api/auth/me is not asked at all.
describe("session probe", () => {
  it("shows the sign-in page from a 200 signed-out answer without asking /api/auth/me", async () => {
    let meCalls = 0;
    server.use(
      http.get("/api/auth/session", () => json({ authenticated: false })),
      http.get("/api/auth/me", () => {
        meCalls++;
        return apiError(401, "unauthenticated");
      }),
    );
    await renderApp("/");
    expect(await screen.findByRole("heading", { level: 1, name: "Sign in" })).toBeInTheDocument();
    expect(meCalls).toBe(0);
  });

  it("opens the app for the user the probe names", async () => {
    server.use(http.get("/api/auth/session", () => json({ authenticated: true, user: owner })));
    await renderApp("/");
    expect(await screen.findByRole("heading", { level: 1, name: "Overview" })).toBeInTheDocument();
  });
});

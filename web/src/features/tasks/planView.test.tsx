// KIN-406: the readable plan, as the task page and the approval screen show it.
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { expectAccessible, renderWithI18n } from "../../test/render";
import { PlanView, orderSteps, type PlanViewData } from "./PlanView";

const plan: PlanViewData = {
  summary: "Add **login** with `bcrypt`.\n\n- API first\n- then the page",
  risk: "L2",
  maxParallel: 2,
  // Out of order on purpose: "ui" waits for "api", the review for both.
  steps: [
    { key: "review", title: "Review the change", repository: "acme/api", role: "reviewer", scope: [], dependsOn: ["ui", "api"], capabilities: [] },
    { key: "ui", title: "Login *page*", repository: "acme/web", scope: ["web/src/login/**"], dependsOn: ["api"], capabilities: ["node"] },
    {
      key: "api",
      title: "Login **API**",
      repository: "acme/api",
      scope: ["internal/login/**", "internal/session/**", "cmd/api/main.go", "go.mod", "go.sum"],
      dependsOn: [],
      capabilities: ["go", "docker"],
      reads: ["acme/web"],
    },
  ],
  contracts: ["`POST /api/login`"],
  migrations: ["0026 sessions table"],
  tests: [],
  docs: [],
};

describe("PlanView", () => {
  it("criterion 1: the header shows the summary, the risk and how many steps run at once", async () => {
    const { container } = await renderWithI18n(<PlanView plan={plan} />);
    expect(screen.getByText("login").tagName).toBe("STRONG");
    expect(screen.getByText("API first").closest("ul")).not.toBeNull();
    const risk = screen.getByText("Risk L2: medium");
    expect(risk.closest(".badge")?.querySelector("svg")).not.toBeNull(); // text + icon, not colour alone
    expect(screen.getByText("Up to 2 steps at once")).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("criterion 2: the steps come in dependency order with their repository, role, files, waits and tools", async () => {
    await renderWithI18n(<PlanView plan={plan} />);
    const steps = screen.getByRole("list", { name: "Steps in order" });
    const items = within(steps).getAllByRole("listitem").filter((li) => li.parentElement === steps);
    expect(items.map((li) => li.querySelector(".plan-step-title")?.textContent)).toEqual(["Login API", "Login page", "Review the change"]);
    const [api, ui, review] = items as [HTMLElement, HTMLElement, HTMLElement];
    expect(within(api).getByText("API").tagName).toBe("STRONG");
    expect(within(api).getByText(/acme\/api · Implementer/)).toBeInTheDocument();
    expect(within(api).getByText("Reads: acme/web")).toBeInTheDocument();
    expect(within(ui).getByText(/After step 1/)).toBeInTheDocument();
    expect(within(review).getByText(/After steps 1, 2/)).toBeInTheDocument();
    expect(within(review).getByText(/Reviewer/)).toBeInTheDocument();
    expect(within(review).getByText("Nothing (review only)")).toBeInTheDocument();
    // Files fold after three; all five open in place.
    const files = within(api).getByRole("list", { name: "Files step 1 may change" });
    expect(within(files).getAllByRole("listitem")).toHaveLength(3);
    await userEvent.setup().click(within(api).getByRole("button", { name: "Show all 5" }));
    expect(within(files).getAllByRole("listitem")).toHaveLength(5);
    const tools = within(api).getByRole("list", { name: "Tools step 1 needs" });
    expect(within(tools).getByText("go")).toBeInTheDocument();
    expect(within(tools).getByText("docker")).toBeInTheDocument();
  });

  it("criterion 3: the impact is labelled lists, empty ones hidden", async () => {
    await renderWithI18n(<PlanView plan={plan} />);
    const impact = screen.getByRole("region", { name: "What else it changes" });
    expect(within(impact).getByText("Contract changes")).toBeInTheDocument();
    expect(within(impact).getByText("POST /api/login").tagName).toBe("CODE");
    expect(within(impact).getByText("Migrations")).toBeInTheDocument();
    expect(within(impact).getByText("0026 sessions table")).toBeInTheDocument();
    expect(within(impact).queryByText("Tests")).not.toBeInTheDocument();
    expect(within(impact).queryByText("Documentation")).not.toBeInTheDocument();
  });

  it("criterion 3: no impact section when every list is empty; the whole repository in words", async () => {
    const bare = { ...plan, maxParallel: 1, contracts: [], migrations: [], steps: [{ ...plan.steps[2]!, scope: ["."], dependsOn: [] }] };
    await renderWithI18n(<PlanView plan={bare} />);
    expect(screen.queryByRole("region", { name: "What else it changes" })).not.toBeInTheDocument();
    expect(screen.getByText("The whole repository")).toBeInTheDocument();
    expect(screen.getByText("One step at a time")).toBeInTheDocument();
  });

  it("criterion 6: the agent's text cannot inject markup or scripts", async () => {
    const evil = { ...plan, summary: '<script>alert(1)</script> [x](javascript:alert(1))', steps: [{ ...plan.steps[2]!, title: '<img src=x onerror="alert(1)">' }] };
    const { container } = await renderWithI18n(<PlanView plan={evil} />);
    expect(container.querySelector("script, img, [onerror], a[href^='javascript']")).toBeNull();
    expect(container).toHaveTextContent("<script>alert(1)</script>");
  });

  it("can leave the header to the page around it", async () => {
    await renderWithI18n(<PlanView plan={plan} header={false} />);
    expect(screen.queryByText("Risk L2: medium")).not.toBeInTheDocument();
    expect(screen.getByText("Up to 2 steps at once")).toBeInTheDocument();
  });

  it("criterion 7: is translated to Russian", async () => {
    const { container } = await renderWithI18n(<PlanView plan={plan} />, "ru");
    expect(screen.getByText("Риск L2: средний")).toBeInTheDocument();
    expect(screen.getByText("До 2 шагов одновременно")).toBeInTheDocument();
    expect(screen.getByRole("list", { name: "Шаги по порядку" })).toBeInTheDocument();
    expect(screen.getByText(/После шагов 1, 2/)).toBeInTheDocument();
    expect(screen.getByRole("region", { name: "Что ещё меняется" })).toBeInTheDocument();
    await expectAccessible(container);
  });
});

describe("live state (KIN-406 criteria 4-5)", () => {
  it("criterion 4: each step shows its state once the task runs; a waiting one says why", async () => {
    const live = { api: { state: "SUCCEEDED" as const }, ui: { state: "WAITING" as const, waitReason: "runner" as const }, review: { state: "PENDING" as const } };
    const { container } = await renderWithI18n(<PlanView plan={plan} live={live} tools={{ ui: { missing: ["node"], help: <p>Install node like this</p> } }} />);
    const steps = screen.getByRole("list", { name: "Steps in order" });
    const [api, ui, review] = within(steps).getAllByRole("listitem").filter((li) => li.parentElement === steps) as [HTMLElement, HTMLElement, HTMLElement];
    expect(within(api).getByText("Succeeded")).toBeInTheDocument();
    expect(within(ui).getByText("Waiting")).toBeInTheDocument();
    expect(within(ui).getByText("Waiting for a machine: no machine of this project has node")).toBeInTheDocument();
    expect(within(review).getByText("Pending")).toBeInTheDocument();
    // How to install it is one fold away, under the reason.
    const help = within(ui).getByText("How to install it");
    expect(help.closest("details")).not.toHaveAttribute("open");
    expect(within(ui).getByText("Install node like this")).toBeInTheDocument();
    expect(within(api).queryByText("How to install it")).not.toBeInTheDocument();
    await expectAccessible(container);
  });

  it("criterion 4: no state before the task runs", async () => {
    await renderWithI18n(<PlanView plan={plan} />);
    expect(screen.queryByText("Waiting")).not.toBeInTheDocument();
    expect(screen.queryByText("Succeeded")).not.toBeInTheDocument();
  });

  it("criterion 5: a tool no machine has is marked by an icon and words, also when the step did not list it", async () => {
    await renderWithI18n(<PlanView plan={plan} tools={{ api: { missing: ["docker", "rust"] } }} />);
    const tools = screen.getByRole("list", { name: "Tools step 1 needs" });
    expect(within(tools).getAllByRole("listitem")).toHaveLength(3);
    const go = within(tools).getByText("go").closest(".chip")!;
    expect(go).not.toHaveClass("chip-missing");
    for (const tool of ["docker", "rust"]) {
      const chip = within(tools).getByText(`${tool}: no machine has it`).closest(".chip")!;
      expect(chip).toHaveClass("chip-missing");
      expect(chip).toHaveTextContent(`${tool}: no machine has it`);
      expect(chip.querySelector("svg")).not.toBeNull();
    }
  });

  it("criterion 4: a step pinned to a machine names that machine, and its chips say the tool is missing there", async () => {
    await renderWithI18n(<PlanView plan={plan} live={{ api: { state: "WAITING", waitReason: "runner" } }} tools={{ api: { missing: ["docker"], machine: "build-box" } }} />);
    expect(screen.getByText("Waiting for a machine: build-box holds this step's work but lacks docker")).toBeInTheDocument();
    expect(screen.getByText("docker: missing on build-box").closest(".chip")).toHaveClass("chip-missing");
    expect(screen.queryByText(/no machine has it/)).not.toBeInTheDocument();
  });

  it("criterion 5: a tool the platform left out is shown among the step's tools, marked", async () => {
    await renderWithI18n(<PlanView plan={plan} tools={{ api: { missing: [], dropped: ["rust"] } }} />);
    const chip = screen.getByText("rust: left out, no machine can report it").closest(".chip")!;
    expect(chip).toHaveClass("chip-missing");
    expect(chip.querySelector("svg")).not.toBeNull();
  });

  it("criteria 4-5: are translated to Russian", async () => {
    await renderWithI18n(<PlanView plan={plan} live={{ ui: { state: "WAITING", waitReason: "runner" } }} tools={{ ui: { missing: ["node"] } }} />, "ru");
    expect(screen.getByText("Ждёт машину: ни у одной машины проекта нет node")).toBeInTheDocument();
    expect(screen.getByText("node: нет ни на одной машине")).toBeInTheDocument();
  });
});

describe("review fixes", () => {
  it("lists the steps waited for with numbers first, in order, then keys the plan lacks", async () => {
    const s = (key: string, dependsOn: string[] = []) => ({ key, title: key, repository: "r", scope: [], dependsOn, capabilities: [] });
    await renderWithI18n(<PlanView plan={{ ...plan, steps: [s("a"), s("b"), s("c", ["zeta", "b", "alpha", "a"])] }} />);
    expect(screen.getByText(/After steps 1, 2, alpha, zeta/)).toBeInTheDocument();
  });

  it("shows the same item twice without a duplicate key warning", async () => {
    const errors = vi.spyOn(console, "error").mockImplementation(() => {});
    try {
      const twice = { ...plan, tests: ["go test ./...", "go test ./..."], steps: [{ ...plan.steps[2]!, scope: ["a.go", "a.go"] }] };
      await renderWithI18n(<PlanView plan={twice} />);
      expect(screen.getAllByText("go test ./...")).toHaveLength(2);
      expect(screen.getAllByText("a.go")).toHaveLength(2);
      expect(errors.mock.calls.flat().join(" ")).not.toMatch(/same key/);
    } finally {
      errors.mockRestore();
    }
  });
});

describe("orderSteps", () => {
  it("keeps the plan's order where nothing waits and survives a cycle or an unknown step", () => {
    const s = (key: string, dependsOn: string[] = []) => ({ key, title: key, repository: "r", scope: [], dependsOn, capabilities: [] });
    expect(orderSteps([s("a"), s("b"), s("c")]).map((x) => x.key)).toEqual(["a", "b", "c"]);
    expect(orderSteps([s("b", ["a"]), s("a")]).map((x) => x.key)).toEqual(["a", "b"]);
    expect(orderSteps([s("a", ["b"]), s("b", ["a"]), s("c")]).map((x) => x.key)).toEqual(["c", "a", "b"]);
    expect(orderSteps([s("a", ["zzz"])]).map((x) => x.key)).toEqual(["a"]);
  });
});

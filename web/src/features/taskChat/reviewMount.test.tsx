// KIN-516: the the merge's review card — Merge sends the reviewed fingerprint; a moved diff is refused and the card refreshed.
import { QueryClientProvider, QueryObserver } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { I18nextProvider } from "react-i18next";
import { MemoryRouter } from "react-router";
import { describe, expect, it } from "vitest";
import type { ReviewCardData, TaskChat as Chat } from "../../api/types";
import { createQueryClient } from "../../app/queryClient";
import { createI18n, loadFullCatalogue } from "../../i18n";
import { json, owner, server } from "../../test/msw";
import { kept, TAIL } from "../request/forget";
import { keys } from "../tasks/queries";
import { useTaskChat } from "./api";
import { MergeReview } from "./MergeReview";
import { ReviewLeftover } from "./ReviewLeftover";

const card = (fingerprint: string, over: Partial<ReviewCardData> = {}): ReviewCardData => ({
  approvalId: "ap1", fingerprint, planRevision: 1, planHash: "h".repeat(64), risk: "L2", canDecide: true, ci: "passed",
  pulls: [{ repository: "acme/api", branch: "feature/x", base: "dev", number: 7, url: "https://github.com/acme/api/pull/7",
    files: ["src/a.go"], filesTotal: 1, ci: "passed", merged: false }],
  reviewer: { verdict: "approve", summary: "ok", findings: 0 }, reworkRound: 0, reworkLimit: 3, ...over,
});
const chat = (review: ReviewCardData | null): Chat => ({ review, messages: [], active: null, wait: null, canAsk: true, maxMessageChars: 4000 });

/** The card where the task's page has it, from the chat read that carries it. */
function Card({ leftover }: { leftover?: boolean }) {
  const q = useTaskChat("t1");
  if (!q.data) return null;
  if (q.data.review) return <MergeReview taskId="t1" card={q.data.review} level={2} />;
  return leftover ? <ReviewLeftover taskId="t1" level={2} /> : <p>none</p>;
}

const showLeftover = () => show(true);

async function show(leftover = false) {
  server.use(http.get("/api/auth/me", () => json(owner)));
  const client = createQueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  const i18n = await createI18n({ lng: "en" });
  await loadFullCatalogue(i18n);
  render(
    <QueryClientProvider client={client}>
      <I18nextProvider i18n={i18n}>
        <MemoryRouter>
          <Card leftover={leftover} />
        </MemoryRouter>
      </I18nextProvider>
    </QueryClientProvider>,
  );
  return client;
}

const writeRework = async (text: string) => {
  await userEvent.click(await screen.findByRole("button", { name: "Rework" }));
  await userEvent.type(screen.getByRole("textbox", { name: "What should change?" }), text);
};
const send = () => userEvent.click(screen.getByRole("button", { name: "Send back to the agent" }));

describe("the merge's review card (KIN-516)", () => {
  it("shows no card without a waiting merge", async () => {
    server.use(http.get("/api/tasks/t1/chat", () => json(chat(null))));
    await show();
    await screen.findByText("none");
    expect(screen.queryByText("Pull request ready for your review")).not.toBeInTheDocument();
  });

  it("sends the fingerprint with Merge; a moved diff is refused as stale and the card is refreshed", async () => {
    let current = "fp-old";
    const bodies: Record<string, unknown>[] = [];
    server.use(
      http.get("/api/tasks/t1/chat", () => json(chat(card(current, current === "fp-old" ? {} : { outsidePlan: ["docs/new.md"] })))),
      http.post("/api/approvals/ap1/approve", async ({ request }) => {
        bodies.push((await request.json()) as Record<string, unknown>);
        current = "fp-new"; // the agent pushed again after the card was read
        return HttpResponse.json({ error: "stale_revision", message: "stale" }, { status: 409 });
      }),
    );
    await show();
    await userEvent.click(await screen.findByRole("button", { name: "Merge into dev" }));
    expect(bodies[0]).toMatchObject({ planRevision: 1, reviewed: "fp-old" });
    expect(await screen.findByText(/1 file outside the plan: docs\/new\.md/)).toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole("alert")).toBeInTheDocument());
  });

  it("a retried rework whose first try went through says it was already sent, not an error", async () => {
    let tries = 0;
    server.use(
      http.get("/api/tasks/t1/chat", () => json(chat(card("fp1")))),
      // The first answer is lost on the way back; the retry finds nothing pending.
      http.post("/api/tasks/t1/review/rework", () => (++tries === 1 ? HttpResponse.json({ error: "internal" }, { status: 502 })
        : HttpResponse.json({ error: "not_ready", message: "x" }, { status: 409 }))),
      http.get("/api/approvals", () => json([{ id: card("fp1").approvalId, state: "superseded" }])),
    );
    await show();
    await userEvent.click(await screen.findByRole("button", { name: "Rework" }));
    await userEvent.type(screen.getByRole("textbox", { name: "What should change?" }), "rename it");
    await userEvent.click(screen.getByRole("button", { name: "Send back to the agent" }));
    await screen.findByRole("alert");
    await userEvent.click(screen.getByRole("button", { name: "Send back to the agent" }));
    await waitFor(() => expect(within(screen.getByRole("region", { name: "Pull request ready for your review" })).getByRole("status")).toHaveTextContent("Already sent back to the agent."));
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("never shows one person's unsent text to the next one signed in (KIN-583)", async () => {
    server.use(http.get("/api/tasks/t1/chat", () => json(chat(card("fp1")))));
    const client = await show();
    await writeRework("only mine");
    server.use(http.get("/api/auth/me", () => json({ ...owner, id: "someone-else" })));
    await act(() => client.refetchQueries({ queryKey: ["me"] }));
    await waitFor(() => expect(screen.queryByDisplayValue("only mine")).not.toBeInTheDocument());
  });

  it("does not take a send lost on an earlier merge request for one on the next (KIN-583)", async () => {
    let approval = "ap1";
    let tries = 0;
    server.use(
      http.get("/api/tasks/t1/chat", () => json(chat(card("fp1", { approvalId: approval })))),
      http.post("/api/tasks/t1/review/rework", () => {
        if (++tries > 1) return HttpResponse.json({ error: "not_ready", message: "x" }, { status: 409 });
        approval = "ap2";
        return HttpResponse.json({ error: "internal" }, { status: 502 });
      }),
      http.get("/api/approvals", () => json([{ id: "ap2", state: "superseded" }])),
    );
    const client = await show();
    await writeRework("rename it");
    await send();
    await waitFor(() => expect(JSON.stringify(client.getQueryData(["task-chat", "t1"]))).toContain("ap2"));
    // KIN-609: the next request has a field of its own; the owner writes it there again.
    expect(screen.getByRole("textbox", { name: "What should change?" })).toHaveValue("");
    await userEvent.type(screen.getByRole("textbox", { name: "What should change?" }), "rename it");
    await send();
    await waitFor(() => expect(screen.getByRole("alert")).toBeInTheDocument());
    expect(screen.queryByText("Already sent back to the agent.")).not.toBeInTheDocument();
  });

  it("forgets the sent text before the task is read again (KIN-583)", async () => {
    server.use(
      http.get("/api/tasks/t1/chat", () => json(chat(card("fp1")))),
      http.post("/api/tasks/t1/review/rework", () => json({ id: "ap1", state: "superseded" })),
    );
    const client = await show();
    const keptAtReread: unknown[] = [];
    const onDevice = () => Object.keys(localStorage).filter((k) => k.startsWith(TAIL)).map((k) => (JSON.parse(localStorage.getItem(k)!) as { value: { text: string } }).value.text).join("");
    const observer = new QueryObserver(client, {
      queryKey: keys.one("t1"),
      queryFn: () => {
        keptAtReread.push(onDevice());
        return {};
      },
    });
    const stop = observer.subscribe(() => {});
    await writeRework("rename it");
    await send();
    await waitFor(() => expect(keptAtReread).toHaveLength(2));
    expect(keptAtReread[1]).toBe("");
    stop();
  });

  it("keeps the rework text over a reload, for its own request: an earlier one's is offered beside it (KIN-609)", async () => {
    let approval = "ap1";
    const reworks: unknown[] = [];
    server.use(
      http.get("/api/tasks/t1/chat", () => json(chat(card("fp1", { approvalId: approval })))),
      http.post("/api/tasks/t1/review/rework", async ({ request }) => {
        reworks.push(await request.json());
        return HttpResponse.json({ id: approval, state: "superseded" });
      }),
    );
    await show();
    await writeRework("rename it");
    cleanup();
    kept.clear();
    await show();
    expect(await screen.findByRole("textbox", { name: "What should change?" })).toHaveValue("rename it");
    expect(screen.getByText("Draft restored")).toBeInTheDocument();
    expect(reworks).toEqual([]);
    cleanup();
    kept.clear();
    approval = "ap2";
    await show();
    expect(await screen.findByRole("region", { name: "Unsent text" })).toHaveTextContent("rename it");
    await userEvent.click(screen.getByRole("button", { name: "Rework" }));
    expect(screen.getByRole("textbox", { name: "What should change?" })).toHaveValue("");
  });

  it("never calls a rework text unsent: it may have arrived, and can be copied or deleted (KIN-609)", async () => {
    let waiting = true;
    server.use(http.get("/api/tasks/t1/chat", () => json(chat(waiting ? card("fp1") : null))), http.get("/api/approvals", () => json([])));
    await show();
    await writeRework("rename it");
    cleanup();
    kept.clear();
    waiting = false;
    await showLeftover();
    const left = await screen.findByRole("region", { name: "Unsent text" });
    expect(left).toHaveTextContent("not confirmed as sent");
    expect(left).not.toHaveTextContent("it was not sent");
    expect(within(left).getByRole("button", { name: "Copy" })).toBeInTheDocument();
    await userEvent.click(within(left).getByRole("button", { name: "Delete draft" }));
    expect(screen.queryByText("rename it")).not.toBeInTheDocument();
  });

  it("says that the changes under review changed since the words were written (KIN-609)", async () => {
    let fp = "fp1";
    server.use(http.get("/api/tasks/t1/chat", () => json(chat(card(fp)))));
    await show();
    await writeRework("rename it");
    const changed = "The changes under review are not the ones you wrote this about.";
    expect(screen.queryByText(changed)).not.toBeInTheDocument();
    cleanup();
    kept.clear();
    fp = "fp2";
    await show();
    expect(await screen.findByRole("textbox", { name: "What should change?" })).toHaveValue("rename it");
    expect(screen.getByText(changed)).toBeInTheDocument();
  });
});

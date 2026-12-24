// KIN-435: what the tests of a task's one chat share: a task, and the feed drawn alone or with its page's address.
import { QueryClientProvider } from "@tanstack/react-query";
import { render } from "@testing-library/react";
import { http } from "msw";
import type { ReactElement } from "react";
import { I18nextProvider } from "react-i18next";
import { MemoryRouter } from "react-router";
import type { TaskDetail } from "../api/types";
import { createQueryClient } from "../app/queryClient";
import { TaskFeed } from "../features/taskFeed/TaskFeed";
import type { Talk } from "../features/taskFeed/api";
import { createI18n, loadFullCatalogue, type Locale } from "../i18n";
import { json, owner, server } from "./msw";

export const feedTask = (over: Partial<Omit<TaskDetail, "task">> & { task?: Partial<TaskDetail["task"]> } = {}): TaskDetail => ({
  revision: null, planning: null, execution: null, canManage: false, canWork: true, canMergeWithoutCI: false, pullRequests: [],
  time: { agentMs: 0, agentStatus: "none", calendarMs: 0, running: false, started: false },
  ...over,
  task: { id: "t1", projectId: "p1", title: "Add billing", state: "COMPLETED", planRevision: 1, createdAt: "2026-12-15T10:00:00Z", updatedAt: "2026-12-15T10:00:00Z", ...over.task },
}) as TaskDetail;

export const talkOf = (over: Partial<Talk> = {}): Talk => ({ kind: "question", maxMessageChars: 4000, hour: { used: 0, max: 30 }, ...over });

export async function renderAlone(ui: ReactElement, { locale = "en", path = "/tasks/t1/talk" }: { locale?: Locale; path?: string } = {}) {
  const client = createQueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  const i18n = await createI18n({ lng: locale });
  await loadFullCatalogue(i18n);
  const all = (x: ReactElement) => (
    <QueryClientProvider client={client}>
      <I18nextProvider i18n={i18n}>
        <MemoryRouter initialEntries={[path]}>{x}</MemoryRouter>
      </I18nextProvider>
    </QueryClientProvider>
  );
  const view = render(all(ui));
  return { ...view, client, show: (x: ReactElement | null) => view.rerender(all(x ?? <></>)) };
}

/** The feed of task t1, for its owner of the page (u1). */
export function renderFeed(d: TaskDetail = feedTask(), options: Parameters<typeof renderAlone>[1] = {}) {
  server.use(http.get("/api/auth/me", () => json(owner)), http.get("/api/tasks/t1", () => json(d)));
  return renderAlone(<TaskFeed taskId="t1" userId="u1" as="screen" />, options);
}

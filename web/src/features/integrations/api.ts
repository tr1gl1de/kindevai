import { keepPreviousData, useMutation, useQuery, useQueryClient, type QueryClient } from "@tanstack/react-query";
import { useEffect, useRef } from "react";
import { api } from "../../api/client";
import { CHECK_POLL_MS, integrationsKey, repositoryChoicesKey } from "./queries";
import { trackerSettingsKey } from "../tracker/settings/api";
import type {
  BoardAccess,
  GHRepository,
  GitHubApp,
  GitHubCandidate,
  GitHubManifest,
  GitHubManifestRequest,
  GitHubRequest,
  Integrations,
  ProjectIntegrations,
  ProjectRepository,
  RepositoryChange,
  RepositoryRequest,
  YouTrackConnection,
  YouTrackProjects,
  YouTrackRequest,
} from "../../api/types";
import { useLastShown } from "../../ui/lastShown";

export { CHECK_POLL_MS, useIntegrations } from "./queries";

const keys = {
  all: integrationsKey,
  project: (id: string) => ["integrations", "project", id] as const,
};

function useYouTrackMutation<V>(fn: (v: V) => Promise<YouTrackConnection>) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: fn,
    // The request may carry the token: do not keep variables around in the mutation cache.
    gcTime: 0,
    onSuccess: (yt) => qc.setQueryData<Integrations>(keys.all, (old) => ({ github: null, ...old, youtrack: yt })),
  });
}

/** Saves a connection and starts its test at once: nobody has to find the button. The saved one stands if the test cannot start. */
async function saveAndTest<T>(path: string, req: unknown): Promise<T> {
  const saved = await api<T>("PUT", path, req);
  return api<T>("POST", `${path}/check`).catch(() => saved);
}

export function useSaveYouTrack() {
  return useYouTrackMutation((req: YouTrackRequest) => saveAndTest<YouTrackConnection>("/api/integrations/youtrack", req));
}

export function useCheckYouTrack() {
  return useYouTrackMutation(() => api<YouTrackConnection>("POST", "/api/integrations/youtrack/check"));
}

export function useDisconnectYouTrack() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => api<void>("DELETE", "/api/integrations/youtrack"),
    onSuccess: () => qc.setQueryData<Integrations>(keys.all, (old) => ({ github: null, ...old, youtrack: null })),
  });
}

export const projectPath = (id: string) => `/api/projects/${encodeURIComponent(id)}`;

function useGitHubMutation<V>(fn: (v: V) => Promise<GitHubApp>, onError?: () => void) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: fn,
    // The request may carry the private key: do not keep variables around in the mutation cache.
    gcTime: 0,
    onError,
    onSuccess: (gh) => {
      qc.setQueryData<Integrations>(keys.all, (old) => ({ youtrack: null, ...old, github: gh }));
      // A new key re-reads every repository from GitHub.
      void qc.invalidateQueries({ queryKey: ["integrations", "project"] });
    },
  });
}

export function useSaveGitHub() {
  return useGitHubMutation((req: GitHubRequest) => saveAndTest<GitHubApp>("/api/integrations/github", req));
}

export function useCheckGitHub() {
  return useGitHubMutation(() => api<GitHubApp>("POST", "/api/integrations/github/check"));
}

/** KIN-613: what becomes of the App that waits: test it again, use it with the losses shown, or give it up. */
export function useGitHubCandidate(action: "check" | "use" | "discard") {
  const qc = useQueryClient();
  return useGitHubMutation(
    (c: GitHubCandidate) =>
      api<GitHubApp>("POST", `/api/integrations/github/candidate/${action}`, { appId: c.appId, ...(action === "use" ? { losing: c.losing } : {}) }),
    // It changed meanwhile: show what is there now.
    () => void qc.invalidateQueries({ queryKey: keys.all }),
  );
}

/** Runs `then` when the App under test took over; what was read with the old one is read again. */
export function useGitHubTakeover(app: GitHubApp | null, then: () => void) {
  const qc = useQueryClient();
  const before = useRef(app);
  useEffect(() => {
    const old = before.current;
    before.current = app;
    if (old?.candidate?.state !== "testing" || !app || app.candidate || old.updatedAt === app.updatedAt) return;
    void qc.invalidateQueries({ queryKey: ["integrations", "project"] });
    void qc.invalidateQueries({ queryKey: ["github", "repositories"] });
    then();
  });
}

export function useDisconnectGitHub() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => api<void>("DELETE", "/api/integrations/github"),
    onSuccess: () => qc.setQueryData<Integrations>(keys.all, (old) => ({ youtrack: null, ...old, github: null })),
  });
}

const manifestKey = ["github", "manifest"] as const;
const manifestPath = "/api/integrations/github/manifest";

/** KIN-280: the one-click way to create the App and its last attempt; polls while the App is being connected. */
export function useGitHubManifest() {
  const qc = useQueryClient();
  return useQuery({
    queryKey: manifestKey,
    queryFn: async ({ signal }) => {
      const before = qc.getQueryData<GitHubManifest>(manifestKey)?.flow?.status;
      const m = await api<GitHubManifest>("GET", manifestPath, undefined, signal);
      if (before === "exchanging" && m.flow?.status === "done") void qc.invalidateQueries({ queryKey: keys.all });
      return m;
    },
    refetchInterval: (q) => (q.state.data?.flow?.status === "exchanging" ? CHECK_POLL_MS : false),
  });
}

/** Opens a flow; the answer is the server's page that hands the browser over to GitHub. */
export function useStartGitHubManifest() {
  return useMutation({ mutationFn: (req: GitHubManifestRequest) => api<{ path: string }>("POST", manifestPath, req) });
}

export function useCancelGitHubManifest() {
  const qc = useQueryClient();
  return useMutation({ mutationFn: () => api<void>("DELETE", manifestPath), onSuccess: () => qc.invalidateQueries({ queryKey: manifestKey }) });
}

/** Hands the temporary code GitHub returned to the server, which exchanges it for the App's credentials. */
export function useReturnFromGitHub() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (req: { code: string; state: string }) => api<GitHubManifest>("POST", `${manifestPath}/return`, req),
    gcTime: 0, // do not keep the code around
    onSuccess: (m) => qc.setQueryData<GitHubManifest>(manifestKey, m),
  });
}

/** The repositories the App reaches, from the last sync; asks again soon while `expected` ones have not shown up. */
export function useReachableRepositories({ enabled = true, expected = false } = {}) {
  return useQuery({
    queryKey: ["github", "repositories", ""],
    enabled,
    queryFn: async ({ signal }) =>
      (await api<{ repositories: GHRepository[] }>("GET", "/api/github/repositories?query=", undefined, signal)).repositories,
    refetchInterval: (q) => (expected && q.state.data?.length === 0 ? 3_000 : false),
  });
}

export function useProjectIntegrations(id: string, enabled = true) {
  return useQuery({
    queryKey: keys.project(id),
    enabled,
    queryFn: ({ signal }) => api<ProjectIntegrations>("GET", `${projectPath(id)}/integrations`, undefined, signal),
    // Reads from GitHub run in the background (outbox); poll until they have a result.
    refetchInterval: (q) => (q.state.data?.repositories.some((r) => r.github?.sync.status === "pending") ? CHECK_POLL_MS : false),
  });
}

export function useSyncRepository(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (repoId: string) => api<ProjectRepository>("POST", `${projectPath(id)}/repositories/${encodeURIComponent(repoId)}/sync`),
    onSuccess: () => qc.invalidateQueries({ queryKey: keys.project(id) }),
  });
}

/** Asks the platform to create the repository's missing integration branch on GitHub (KIN-308), then to read it again. */
export function useCreateBranch(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (repo: ProjectRepository) =>
      api<ProjectRepository>("POST", `${projectPath(id)}/repositories/${encodeURIComponent(repo.id)}/branch`, { branch: repo.integrationBranch }),
    onSettled: () => qc.invalidateQueries({ queryKey: keys.project(id) }),
  });
}

const youtrackProjectsKey = ["integrations", "youtrack-projects"] as const;
const youtrackProjectsPath = "/api/integrations/youtrack/projects";

/** The YouTrack projects to choose from (KIN-322); polls while they are being read. */
export function useYouTrackProjects(query: string) {
  const q = useQuery({
    meta: { scope: "youtrack projects" },
    queryKey: [...youtrackProjectsKey, query],
    queryFn: ({ signal }) => api<YouTrackProjects>("GET", `${youtrackProjectsPath}?query=${encodeURIComponent(query)}`, undefined, signal),
    placeholderData: keepPreviousData, // the list does not blink while the search changes
    refetchInterval: (read) => (read.state.data?.check.status === "pending" ? CHECK_POLL_MS : false),
  });
  return useLastShown(q, "", query, true);
}

/** Has the server read the projects from YouTrack again. */
export function useRefreshYouTrackProjects() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => api<YouTrackProjects>("POST", `${youtrackProjectsPath}/refresh`),
    onSettled: () => qc.invalidateQueries({ queryKey: youtrackProjectsKey }),
  });
}

export function useBindYouTrackProject(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (req: { shortName: string; boardAccess?: BoardAccess }) => api<ProjectIntegrations>("PUT", `${projectPath(id)}/integrations/youtrack`, req),
    onSuccess: (pi) => {
      qc.setQueryData(keys.project(id), pi);
      void qc.invalidateQueries({ queryKey: youtrackProjectsKey }); // which projects are taken
      void qc.invalidateQueries({ queryKey: ["youtrack-issues", id] });
      // KIN-248: a new link makes YouTrack the project's tracker; the intake status shows the link.
      return Promise.all([qc.invalidateQueries({ queryKey: trackerSettingsKey(id) }), qc.invalidateQueries({ queryKey: ["integrations", "intake", "project", id] })]);
    },
  });
}

/** A project's repositories changed: its registry, what a task may start in (KIN-351) and the setup guide's "any repository" answer (KIN-162). */
export function invalidateRepositories(qc: QueryClient, id: string) {
  return Promise.all([qc.invalidateQueries({ queryKey: keys.project(id) }), qc.invalidateQueries({ queryKey: repositoryChoicesKey(id) }), qc.invalidateQueries({ queryKey: ["setup-guide"] })]);
}

/** Registers several repositories, all or none (KIN-324); an error's body names the one in the way (`repository`). */
export function useAddRepositories(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (repositories: RepositoryRequest[]) =>
      api<{ repositories: ProjectRepository[] }>("POST", `${projectPath(id)}/repositories/batch`, { repositories }),
    onSuccess: () => invalidateRepositories(qc, id),
  });
}

/** Registers one in a project that may have been created a moment ago (the setup guide, KIN-282). */
export function useRegisterRepository() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ projectId, ...req }: RepositoryRequest & { projectId: string }) =>
      api<ProjectRepository>("POST", `${projectPath(projectId)}/repositories`, req),
    onSuccess: (_, { projectId }) => invalidateRepositories(qc, projectId),
  });
}

export function useUpdateRepository(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ repoId, ...change }: RepositoryChange & { repoId: string }) =>
      api<ProjectRepository>("PUT", `${projectPath(id)}/repositories/${encodeURIComponent(repoId)}`, change),
    onSuccess: () => qc.invalidateQueries({ queryKey: keys.project(id) }),
  });
}

export function useRemoveRepository(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (repoId: string) => api<void>("DELETE", `${projectPath(id)}/repositories/${encodeURIComponent(repoId)}`),
    onSuccess: () => invalidateRepositories(qc, id),
  });
}

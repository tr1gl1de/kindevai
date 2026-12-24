import { useQuery } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { Project } from "../../api/types";

// KIN-284: what the first visit (menu, project tree, Overview) reads; the pages' hooks stay in api.ts, which re-exports these.

export const keys = {
  all: ["projects"] as const,
  one: (id: string) => ["projects", id] as const,
  members: (id: string) => ["projects", id, "members"] as const,
};

export function useProjects(enabled = true) {
  return useQuery({ enabled, queryKey: keys.all, queryFn: ({ signal }) => api<Project[]>("GET", "/api/projects", undefined, signal) });
}

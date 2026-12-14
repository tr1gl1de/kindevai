import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../../api/client";
import type { MemberStarts, MemberStartsNotice } from "../../api/types";

const key = (id: string) => ["member-starts", id] as const;
const noticeKey = ["member-starts", "notice"] as const;
const path = (id: string) => `/api/projects/${encodeURIComponent(id)}/member-starts`;
const noticePath = "/api/member-starts/notice";

export function useMemberStarts(projectId: string) {
  return useQuery({ queryKey: key(projectId), queryFn: ({ signal }) => api<MemberStarts>("GET", path(projectId), undefined, signal) });
}

export function useSetMemberStarts(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (enabled: boolean) => api<MemberStarts>("PUT", path(projectId), { enabled }),
    onSuccess: (v) => {
      qc.setQueryData(key(projectId), v);
      void qc.invalidateQueries({ queryKey: noticeKey });
    },
  });
}

/** The Owner's projects from before the setting whose members cannot start agents yet. */
export function useMemberStartsNotice() {
  return useQuery({ queryKey: noticeKey, queryFn: ({ signal }) => api<MemberStartsNotice>("GET", noticePath, undefined, signal) });
}

export function useAnswerMemberStartsNotice() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: { projects: string[]; allow: boolean }) => api<MemberStartsNotice>("POST", noticePath, body),
    onSuccess: (v, { projects }) => {
      qc.setQueryData(noticeKey, v);
      for (const id of projects) void qc.invalidateQueries({ queryKey: key(id) }); // the project's Autonomy tab
    },
  });
}

import { OrchestratorChat, type ProjectChatSlots } from "./OrchestratorChat";

export { MAX_BYTES, type ProjectChatSlots } from "./OrchestratorChat";

/** The project's chat: the orchestrator's chat (KIN-656) over one project. */
export function ProjectChat(props: { projectId: string; userId: string; screen?: boolean } & ProjectChatSlots) {
  return <OrchestratorChat {...props} />;
}

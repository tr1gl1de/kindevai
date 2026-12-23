import { taskChatHash } from "../telegram/webapp";

/** Where a task's chat stands: a screen of its own without a right panel, else the panel beside the task (KIN-435). */
export const talkPath = (taskId: string, screen: boolean) => `/tasks/${encodeURIComponent(taskId)}${screen ? "/talk" : taskChatHash}`;

import { createContext, useContext } from "react";
import type { Project } from "../../api/types";

/**
 * True where the project's chat already stands in the shell's right panel (the workbench on a computer): the project
 * page then offers no "Chat" button and the full-page address leads to the project (KIN-542).
 */
export const ChatInPanelContext = createContext(false);
export const useChatInPanel = () => useContext(ChatInPanelContext);

/** The project's chat is for those who manage it; the server answers 404 to the rest. */
export const canChat = (p: Pick<Project, "myRole">) => p.myRole === "owner" || p.myRole === "project_admin";

/**
 * KIN-657: true where the shell's right panel holds the main chat (the workbench from 1024 px): "/" is then the Overview
 * alone, elsewhere it offers the chat beside the Overview.
 */
export const MainChatInPanelContext = createContext(false);

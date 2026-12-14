/** The last board opened (or the board of the last card), for the navigation's Board entry and Telegram's Back button. */
const LAST_BOARD_KEY = "kindevai.lastBoard";

export function rememberBoard(projectId: string) {
  try {
    localStorage.setItem(LAST_BOARD_KEY, projectId);
  } catch {
    // storage may be unavailable (private mode, a Mini App webview): the nav then opens the first project's board
  }
}

export function lastBoard(): string | null {
  try {
    return localStorage.getItem(LAST_BOARD_KEY);
  } catch {
    return null;
  }
}

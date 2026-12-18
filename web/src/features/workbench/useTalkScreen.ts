import { useMediaQuery } from "../../ui/useMediaQuery";
import { useTelegramLaunch } from "../telegram/TelegramContext";

/** KIN-395/428: no right panel (narrower than 1024 px, or the Mini App): the talk and the task chat are screens of their own. */
export function useTalkScreen(): boolean {
  const wide = useMediaQuery("(min-width: 1024px)");
  const telegram = useTelegramLaunch() !== null;
  return !wide || telegram;
}

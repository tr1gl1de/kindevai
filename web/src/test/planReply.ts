import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import type { Locale } from "../i18n";
import { renderApp } from "./render";

/** KIN-684: the task page's plan with its reply open: the field stands there on demand, or already where something is begun. */
export async function openPlanReply(locale: Locale = "en") {
  const r = await renderApp("/tasks/t1?tab=plan", locale);
  const region = await screen.findByRole("region", { name: locale === "ru" ? "Обсуждение плана" : "Plan discussion" }, { timeout: 15_000 });
  const reply = () => within(region).queryByRole("button", { name: locale === "ru" ? "Ответить на план" : "Reply to the plan" });
  await waitFor(() => {
    if (!reply() && !region.querySelector("form.composer")) throw new Error("no field and no way to open it yet");
  });
  const button = reply();
  if (button) fireEvent.click(button);
  return r;
}

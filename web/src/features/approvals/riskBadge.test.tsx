// KIN-686: the risk of a plan looks the same on the plan and where its approval is asked for.
import { render } from "@testing-library/react";
import { I18nextProvider } from "react-i18next";
import { expect, it } from "vitest";
import { createI18n } from "../../i18n";
import { PlanRiskBadge } from "../tasks/PlanView";
import { RiskBadge } from "./badges";

it.each([["L0", "neutral"], ["L1", "neutral"], ["L2", "warning"], ["L3", "danger"]] as const)("shows %s in tone %s with one icon on both", async (risk, tone) => {
  const i18n = await createI18n({ lng: "en" });
  const { container } = render(
    <I18nextProvider i18n={i18n}>
      <RiskBadge risk={risk} />
      <PlanRiskBadge risk={risk} />
    </I18nextProvider>,
  );
  const [short, plan] = [...container.querySelectorAll(".badge")];
  expect(short).toHaveClass(`tone-${tone}`);
  expect(plan).toHaveClass(`tone-${tone}`);
  expect(short).toHaveTextContent(risk);
  expect(short!.querySelector("svg")!.innerHTML).toBe(plan!.querySelector("svg")!.innerHTML);
});

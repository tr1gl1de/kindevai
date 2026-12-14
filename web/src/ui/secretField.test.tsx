import { fireEvent, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expectAccessible, renderWithI18n } from "../test/render";
import { SecretField } from "./SecretField";

describe("SecretField (KIN-383)", () => {
  it("is no password field for a browser or a password manager", async () => {
    const { container } = await renderWithI18n(<SecretField label="Bot token" hint="From BotFather" defaultValue="s3cret" />);
    const input = screen.getByLabelText("Bot token");
    expect(input).toHaveAttribute("type", "text");
    expect(input).toHaveClass("masked");
    for (const [name, value] of Object.entries({
      autocomplete: "off",
      spellcheck: "false", // Chrome's enhanced spell check would send the text away
      autocapitalize: "none",
      "data-1p-ignore": "true",
      "data-bwignore": "true",
      "data-lpignore": "true",
    }))
      expect(input).toHaveAttribute(name, value);
    expect(input).toHaveAccessibleDescription("From BotFather");
    await expectAccessible(container);
  });

  it("shows and hides the value (RU)", async () => {
    await renderWithI18n(<SecretField label="Токен бота" />, "ru");
    const input = screen.getByLabelText("Токен бота");
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Показать: Токен бота" }));
    expect(input).not.toHaveClass("masked");
    await user.click(screen.getByRole("button", { name: "Скрыть: Токен бота" }));
    expect(input).toHaveClass("masked");
  });

  it("lets nobody copy the value while it is hidden, as a password field does", async () => {
    await renderWithI18n(<SecretField label="Bot token" defaultValue="s3cret" />);
    const input = screen.getByLabelText("Bot token");
    for (const copy of [fireEvent.copy, fireEvent.cut, fireEvent.dragStart]) expect(copy(input)).toBe(false);
    await userEvent.setup().click(screen.getByRole("button", { name: "Show: Bot token" }));
    expect(fireEvent.copy(input)).toBe(true);
  });

  it("shows a value made for copying, and hides it again on demand", async () => {
    await renderWithI18n(<SecretField label="Webhook secret" revealed />);
    const input = screen.getByLabelText("Webhook secret");
    expect(input).not.toHaveClass("masked");
    await userEvent.setup().click(screen.getByRole("button", { name: "Hide: Webhook secret" }));
    expect(input).toHaveClass("masked");
  });
});

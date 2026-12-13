import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { useKeepFocus } from "./show";

function Page({ state, dialog }: { state: string; dialog?: boolean }) {
  useKeepFocus(state);
  return (
    <>
      <h1 tabIndex={-1}>Machines</h1>
      {state === "before" && <button>Revoke</button>}
      {dialog && <dialog open />}
    </>
  );
}

describe("the focus after the pressed button went away", () => {
  it("goes to the heading", () => {
    const { rerender } = render(<Page state="before" />);
    screen.getByRole("button").focus();
    rerender(<Page state="after" />);
    expect(screen.getByRole("heading")).toHaveFocus();
  });

  it("stays out of the page while a dialog is open", () => {
    const { rerender } = render(<Page state="before" dialog />);
    rerender(<Page state="after" dialog />);
    expect(document.body).toHaveFocus();
  });
});

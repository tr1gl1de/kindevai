// KIN-332: the atoms of the interface (RFC KIN-A-35, section 28): their names, states and what they never do.
import { act, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createRef, useRef, useState, type ReactNode } from "react";
import { describe, expect, it, vi } from "vitest";
import { expectAccessible, renderWithI18n } from "../test/render";
import { Avatar, initials } from "./Avatar";
import { BareButton, Button, IconButton } from "./Button";
import { Checkbox, Radio, RadioGroup, Switch } from "./Choice";
import { CopyButton } from "./CopyButton";
import { ExternalLink } from "./ExternalLink";
import { Input, Select, TextArea } from "./Input";
import { Meter } from "./Meter";
import { NotifyProvider } from "./notify";
import { Progress } from "./Progress";
import { Spinner } from "./Spinner";

describe("BareButton", () => {
  it("keeps the look of its class and never submits the form around it", async () => {
    const onSubmit = vi.fn<() => void>();
    const onClick = vi.fn<() => void>();
    await renderWithI18n(
      <form onSubmit={onSubmit}>
        <BareButton className="tab-link" onClick={onClick}>
          More
        </BareButton>
      </form>,
    );
    const button = screen.getByRole("button", { name: "More" });
    expect(button).toHaveClass("tab-link");
    expect(button).not.toHaveClass("button");
    await userEvent.setup().click(button);
    expect(onClick).toHaveBeenCalledOnce();
    expect(onSubmit).not.toHaveBeenCalled();
  });
});

describe("Checkbox, Radio and Switch", () => {
  const one = (Control: typeof Checkbox | typeof Switch | typeof Radio, props: { onChange?: (on: boolean) => void; checked?: boolean; note?: string; busy?: boolean; disabled?: boolean }, name: ReactNode) =>
    Control === Radio ? (
      <RadioGroup legend="Mode" value={props.checked ? "a" : undefined} onValueChange={() => props.onChange?.(true)}>
        <Radio value="a" note={props.note} busy={props.busy} disabled={props.disabled}>
          {name}
        </Radio>
      </RadioGroup>
    ) : (
      <Toggle Control={Control as typeof Checkbox} checked={props.checked} onCheckedChange={props.onChange} note={props.note} busy={props.busy} disabled={props.disabled}>
        {name}
      </Toggle>
    );
  const Toggle = ({ Control, ...p }: Parameters<typeof Checkbox>[0] & { Control: typeof Checkbox }) => <Control {...p} />;

  it.each([
    ["checkbox", Checkbox],
    ["radio", Radio],
    ["switch", Switch],
  ] as const)("a %s is named by its text and toggles by a press on it", async (role, Control) => {
    const onChange = vi.fn<(on: boolean) => void>();
    const { container } = await renderWithI18n(one(Control, { checked: false, onChange }, "Ask me first"));
    await userEvent.setup().click(screen.getByText("Ask me first"));
    expect(screen.getByRole(role, { name: "Ask me first" })).toBeInTheDocument();
    expect(onChange).toHaveBeenCalledExactlyOnceWith(true);
    await expectAccessible(container);
  });

  it.each([
    ["checkbox", Checkbox],
    ["switch", Switch],
  ] as const)("a %s toggles by Space (APG)", async (role, Control) => {
    await renderWithI18n(<Control>Ask me first</Control>);
    const user = userEvent.setup();
    await user.tab();
    const box = screen.getByRole(role, { name: "Ask me first" });
    expect(box).toHaveFocus();
    await user.keyboard(" ");
    expect(box).toBeChecked();
    await user.keyboard(" ");
    expect(box).not.toBeChecked();
  });

  it("a checkbox ignores Enter, which submits a form instead (APG)", async () => {
    await renderWithI18n(<Checkbox>Ask me first</Checkbox>);
    const user = userEvent.setup();
    await user.tab();
    await user.keyboard("{Enter}");
    expect(screen.getByRole("checkbox", { name: "Ask me first" })).not.toBeChecked();
  });

  it("keeps the hint out of the name and reads it as the description", async () => {
    const { container } = await renderWithI18n(
      <Checkbox defaultChecked hint="Only public repositories." aria-describedby="more">
        Trusted
      </Checkbox>,
    );
    const box = screen.getByRole("checkbox", { name: "Trusted" });
    expect(box).toHaveAccessibleDescription("Only public repositories.");
    expect(box.getAttribute("aria-describedby")).toMatch(/ more$/);
    expect(box).not.toHaveAttribute("aria-invalid");
    await expectAccessible(container.querySelector(".check-block")!);
  });

  it("takes a press on its note, which is the description and not a part of the name", async () => {
    const onChange = vi.fn<(on: boolean) => void>();
    const { container } = await renderWithI18n(one(Radio, { checked: false, onChange, note: "You confirm every step." }, <strong>Ask me</strong>));
    const radio = screen.getByRole("radio", { name: "Ask me" });
    expect(radio).toHaveAccessibleDescription("You confirm every step.");
    await userEvent.setup().click(screen.getByText("You confirm every step."));
    expect(onChange).toHaveBeenCalledExactlyOnceWith(true);
    await expectAccessible(container);
  });

  it("says what is wrong next to the box", async () => {
    await renderWithI18n(
      <Checkbox defaultChecked={false} error="Confirm to go on.">
        I trust this repository
      </Checkbox>,
    );
    const box = screen.getByRole("checkbox", { name: "I trust this repository" });
    expect(box).toBeInvalid();
    expect(box).toHaveAccessibleDescription("Confirm to go on.");
  });

  it("is the same box when its error appears, so the focus a form gives it stays", async () => {
    function Form() {
      const [asked, setAsked] = useState(false);
      const box = useRef<HTMLButtonElement>(null);
      return (
        <>
          <Checkbox ref={box} defaultChecked={false} error={asked ? "Confirm to go on." : undefined}>
            I trust this repository
          </Checkbox>
          <Button
            onClick={() => {
              setAsked(true);
              box.current?.focus();
            }}
          >
            Go on
          </Button>
        </>
      );
    }
    await renderWithI18n(<Form />);
    await userEvent.setup().click(screen.getByRole("button", { name: "Go on" }));
    expect(screen.getByRole("checkbox")).toHaveAccessibleDescription("Confirm to go on.");
    expect(screen.getByRole("checkbox")).toHaveFocus();
  });

  it("is only the box when it is named by aria-label", async () => {
    const { container } = await renderWithI18n(<Checkbox aria-label="Select runner-1" defaultChecked />);
    expect(screen.getByRole("checkbox", { name: "Select runner-1" })).toBeChecked();
    expect(container.querySelector("label")).toBeNull();
  });

  it("keeps the focus and ignores presses while its change is being saved", async () => {
    const onChange = vi.fn<() => void>();
    await renderWithI18n(
      <Switch busy checked onCheckedChange={onChange}>
        Mute
      </Switch>,
    );
    const user = userEvent.setup();
    const toggle = screen.getByRole("switch", { name: "Mute" });
    await user.click(toggle);
    expect(toggle).toHaveFocus();
    expect(toggle).toHaveAttribute("aria-disabled", "true");
    expect(toggle).toBeChecked();
    expect(onChange).not.toHaveBeenCalled();
  });

  it("shows no state that is not saved: a busy control that keeps its own value does not toggle either", async () => {
    await renderWithI18n(
      <Checkbox busy defaultChecked>
        Keep
      </Checkbox>,
    );
    await userEvent.setup().click(screen.getByText("Keep"));
    expect(screen.getByRole("checkbox", { name: "Keep" })).toBeChecked();
  });

  it("does nothing when disabled", async () => {
    const onChange = vi.fn<() => void>();
    await renderWithI18n(one(Radio, { checked: false, onChange, disabled: true }, "System service"));
    await userEvent.setup().click(screen.getByText("System service"));
    expect(onChange).not.toHaveBeenCalled();
  });

  it("submits with the form it is in, as a native box would", async () => {
    let sent: [string, FormDataEntryValue][] = [];
    await renderWithI18n(
      <form onSubmit={(e) => { e.preventDefault(); sent = [...new FormData(e.currentTarget)]; }}>
        <Checkbox name="trusted" value="yes" defaultChecked>Trusted</Checkbox>
        <Switch name="muted" defaultChecked={false}>Muted</Switch>
        <RadioGroup legend="Mode" name="mode" value="b" onValueChange={() => {}}>
          <Radio value="a">A</Radio>
          <Radio value="b">B</Radio>
        </RadioGroup>
        <Button type="submit">Save</Button>
      </form>,
    );
    await userEvent.setup().click(screen.getByRole("button", { name: "Save" }));
    expect(sent).toEqual([["trusted", "yes"], ["mode", "b"]]);
  });
});

describe("RadioGroup", () => {
  function Mode({ onChange }: { onChange?: (v: string) => void }) {
    const [v, setV] = useState<"ask" | "auto" | "off">("auto");
    return (
      <RadioGroup legend="When to ask" hint="You can change it later." value={v} onValueChange={(x) => { setV(x); onChange?.(x); }}>
        <Radio value="ask">Always</Radio>
        <Radio value="auto">Only for risky steps</Radio>
        <Radio value="off" disabled>Never</Radio>
      </RadioGroup>
    );
  }

  it("is a named group whose hint describes it", async () => {
    const { container } = await renderWithI18n(<Mode />);
    const group = screen.getByRole("radiogroup", { name: "When to ask" });
    expect(group).toHaveAccessibleDescription("You can change it later.");
    expect(screen.getByRole("radio", { name: "Only for risky steps" })).toBeChecked();
    await expectAccessible(container);
  });

  it("is one Tab stop on the chosen option; the arrows move and choose, past a disabled one (APG)", async () => {
    const onChange = vi.fn<(v: string) => void>();
    await renderWithI18n(
      <>
        <Mode onChange={onChange} />
        <Button>After</Button>
      </>,
    );
    const user = userEvent.setup();
    await user.tab();
    expect(screen.getByRole("radio", { name: "Only for risky steps" })).toHaveFocus();
    // Held as a person holds it: Radix moves the focus a tick later and chooses only while the arrow is down.
    await user.keyboard("{ArrowDown>}");
    await waitFor(() => expect(screen.getByRole("radio", { name: "Always" })).toHaveFocus());
    await user.keyboard("{/ArrowDown}");
    expect(screen.getByRole("radio", { name: "Always" })).toBeChecked();
    expect(onChange).toHaveBeenLastCalledWith("ask");
    await user.tab();
    expect(screen.getByRole("button", { name: "After" })).toHaveFocus();
  });

  it("says a Radio outside a RadioGroup is a mistake, by name", async () => {
    vi.spyOn(console, "error").mockImplementation(() => {});
    await expect(renderWithI18n(<Radio value="a">A</Radio>)).rejects.toThrow("ui/Radio must be inside a ui/RadioGroup");
    vi.mocked(console.error).mockRestore();
  });

  it("reads its error once: as the description, not as an alert too", async () => {
    await renderWithI18n(
      <RadioGroup legend="Mode" error="Choose a mode." value={undefined} onValueChange={() => {}}>
        <Radio value="a">A</Radio>
      </RadioGroup>,
    );
    expect(screen.getByRole("radiogroup", { name: "Mode" })).toHaveAccessibleDescription("Choose a mode.");
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("says what is wrong with the answer; focusing it after a failed save puts the focus on its option", async () => {
    const ref = createRef<HTMLFieldSetElement>();
    await renderWithI18n(
      <RadioGroup legend="Mode" error="Choose a mode." ref={ref} value={undefined} onValueChange={() => {}}>
        <Radio value="a">A</Radio>
      </RadioGroup>,
    );
    const group = screen.getByRole("radiogroup", { name: "Mode" });
    expect(group).toHaveAccessibleDescription("Choose a mode.");
    expect(group).toBeInvalid();
    act(() => ref.current?.focus());
    expect(screen.getByRole("radio", { name: "A" })).toHaveFocus();
  });
});

describe("Input, TextArea and Select", () => {
  it("marks an invalid value and passes everything else on", async () => {
    const { container } = await renderWithI18n(
      <>
        <Input aria-label="Name" invalid defaultValue="x" />
        <TextArea aria-label="Text" invalid defaultValue="x" />
        <Select aria-label="Role" invalid defaultValue="b">
          <option value="a">A</option>
          <option value="b">B</option>
        </Select>
        <Input aria-label="Fine" type="email" />
      </>,
    );
    expect(screen.getByRole("textbox", { name: "Name" })).toBeInvalid();
    expect(screen.getByRole("textbox", { name: "Text" })).toBeInvalid();
    expect(screen.getByRole("combobox", { name: "Role" })).toBeInvalid();
    expect(screen.getByRole("combobox", { name: "Role" })).toHaveValue("b");
    expect(screen.getByRole("textbox", { name: "Fine" })).not.toHaveAttribute("aria-invalid");
    await expectAccessible(container);
  });
});

describe("Button states", () => {
  it("puts a tick in the place of the icon once the action is done; the name stays", async () => {
    function Save() {
      const [done, setDone] = useState(false);
      return (
        <Button icon={<svg data-testid="own" />} done={done} onClick={() => setDone(true)}>
          Copy
        </Button>
      );
    }
    await renderWithI18n(<Save />);
    const button = screen.getByRole("button", { name: "Copy" });
    await userEvent.setup().click(button);
    expect(screen.queryByTestId("own")).not.toBeInTheDocument();
    expect(button.querySelectorAll(".button-icon .button-done")).toHaveLength(1);
    expect(button).toHaveAccessibleName("Copy");
    expect(button).toBeEnabled(); // the moment of success never blocks the next press
  });

  it("shows a busy icon button without losing its name", async () => {
    const { container } = await renderWithI18n(<IconButton label="Refresh" icon={<svg />} loading />);
    const button = screen.getByRole("button", { name: "Refresh" });
    expect(button).toBeDisabled();
    expect(button).toHaveAttribute("aria-busy", "true");
    expect(button.querySelector(".spinner")).not.toBeNull();
    await expectAccessible(container);
  });

  it("shows the tick on a Copy button for a moment, then its icon again", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      const user = userEvent.setup({ advanceTimers: (ms) => vi.advanceTimersByTime(ms) });
      await renderWithI18n(
        <NotifyProvider>
          <CopyButton text="abc" failedHint="Select the text." />
        </NotifyProvider>,
      );
      const button = screen.getByRole("button", { name: "Copy" });
      await user.click(button);
      await vi.waitFor(() => expect(button.querySelector(".button-done")).not.toBeNull());
      await act(() => vi.advanceTimersByTimeAsync(2_000));
      expect(button.querySelector(".button-done")).toBeNull();
    } finally {
      vi.useRealTimers();
    }
  });
});

describe("Progress", () => {
  it("is a named progressbar; its sheen is there only while something works", async () => {
    const { container, rerender } = await renderWithI18n(<Progress aria-label="Uploading plan.pdf" value={0.4} max={1} active />);
    const bar = screen.getByRole("progressbar", { name: "Uploading plan.pdf" });
    expect(bar).toHaveAttribute("value", "0.4");
    expect(container.querySelector(".progress-active")).toContainElement(bar);
    await expectAccessible(container);
    rerender(<Progress aria-label="Uploading plan.pdf" value={1} max={1} />);
    expect(container.querySelector(".progress-active")).toBeNull();
  });

  it("shows an unknown value as an empty bar, never as a busy one", async () => {
    await renderWithI18n(<Progress aria-label="Disk" value={null} aria-valuetext="Unknown" />);
    expect(screen.getByRole("progressbar", { name: "Disk" })).toHaveAttribute("value", "0");
  });

  it("is the bar of a Meter", async () => {
    const { container } = await renderWithI18n(<Meter label="Download" value={30} valueText="30%" tone="ok" active />);
    expect(container.querySelector(".meter .progress-active > progress.meter-track")).not.toBeNull();
  });
});

describe("Avatar, Spinner and ExternalLink", () => {
  it("takes two letters of a name", () => {
    expect(["owner", "alice.smith", "anna k", "иван-петров", "x", "...", "Anna (dev)"].map(initials)).toEqual(["OW", "AS", "AK", "ИП", "X", ".", "AD"]);
  });

  it("is decorative: the name beside it says who it is", async () => {
    const { container } = await renderWithI18n(<Avatar name="alice.smith" size="lg" />);
    expect(container.firstElementChild).toHaveAttribute("aria-hidden", "true");
    expect(container.firstElementChild).toHaveClass("avatar", "avatar-lg");
    expect(container).toHaveTextContent("AS");
  });

  it("hides the spinner from screen readers: the text beside it says what goes on", async () => {
    const { container } = await renderWithI18n(<Spinner size="sm" />);
    expect(container.firstElementChild).toHaveAttribute("aria-hidden", "true");
    expect(container.firstElementChild).toHaveClass("spinner", "spinner-sm");
  });

  it("opens another site in a new tab that cannot reach back", async () => {
    await renderWithI18n(<ExternalLink href="https://example.com/x">The issue</ExternalLink>);
    const link = screen.getByRole("link", { name: "The issue" });
    expect(link).toHaveAttribute("target", "_blank");
    expect(link).toHaveAttribute("rel", "noopener noreferrer");
    expect(link.querySelector("svg")).toHaveAttribute("aria-hidden", "true");
  });
});

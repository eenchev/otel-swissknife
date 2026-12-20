import { act, fireEvent, render, screen } from "@testing-library/preact";

import { DialogHost, askConfirm, askText, tell } from "./dialog";

describe("dialogs", () => {
  it("confirms with the main button and cancels with Esc", async () => {
    render(<DialogHost />);
    let yes: Promise<boolean> = Promise.resolve(false);
    await act(() => {
      yes = askConfirm({ title: "Restart it?", text: "It restarts.", ok: "Restart", danger: true });
    });
    expect(screen.getByRole("dialog", { name: "Restart it?" })).toBeTruthy();
    const ok = screen.getByRole("button", { name: "Restart" });
    expect(ok.className).toBe("danger");
    expect(document.activeElement).toBe(ok);
    fireEvent.click(ok);
    expect(await yes).toBe(true);
    await act(() => {
      yes = askConfirm({ title: "Send?", ok: "Send" });
    });
    fireEvent.keyDown(screen.getByRole("dialog"), { key: "Escape" });
    expect(await yes).toBe(false);
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("asks for a text, and a click on the dimmed page cancels", async () => {
    const { container } = render(<DialogHost />);
    let name: Promise<string | null> = Promise.resolve(null);
    await act(() => {
      name = askText({ title: "Save draft", label: "Draft name", ok: "Save" });
    });
    const save = screen.getByRole<HTMLButtonElement>("button", { name: "Save" });
    expect(save.disabled).toBe(true);
    fireEvent.input(screen.getByLabelText("Draft name"), { target: { value: " mine " } });
    fireEvent.keyDown(screen.getByLabelText("Draft name"), { key: "Enter" });
    expect(await name).toBe("mine");
    await act(() => {
      name = askText({ title: "Save draft", label: "Draft name", ok: "Save" });
    });
    const backdrop = container.querySelector(".dialog-backdrop");
    if (!backdrop) {
      throw new Error("no backdrop");
    }
    fireEvent.click(backdrop);
    expect(await name).toBeNull();
  });

  it("shows a message with one button, one dialog at a time", async () => {
    render(<DialogHost />);
    let first: Promise<void> = Promise.resolve();
    let second: Promise<boolean> = Promise.resolve(false);
    await act(() => {
      first = tell({ title: "Cannot open", text: "Gone." });
      second = askConfirm({ title: "Next?", ok: "Go" });
    });
    expect(screen.getByRole("alertdialog", { name: "Cannot open" })).toBeTruthy();
    expect(screen.queryByText("Cancel")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "OK" }));
    await first;
    fireEvent.click(await screen.findByRole("button", { name: "Go" }));
    expect(await second).toBe(true);
  });
});

// pick chooses a value in a Select in a test: it opens the list and clicks the option.
import { fireEvent } from "@testing-library/preact";

export function pick(combo: HTMLElement, value: string): void {
  fireEvent.click(combo);
  const opt = document.querySelector(`[role="option"][data-value="${CSS.escape(value)}"]`);
  if (!opt) {
    throw new Error(`no option ${value}`);
  }
  fireEvent.click(opt);
}

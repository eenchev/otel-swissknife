import { fireEvent, render, screen } from "@testing-library/preact";
import type { DestConfig } from "../lib/types";
import { QueueRetry } from "./otlpFields";

const dest = (enabled: boolean | null): DestConfig =>
  ({ queue: { size: 1, workers: 1 }, retry: { enabled, initial_interval: "5s" } }) as DestConfig;

describe("QueueRetry", () => {
  it("edits the back-off times while retries can run", () => {
    const set = vi.fn();
    render(<QueueRetry f={dest(true)} set={set} />);
    fireEvent.input(screen.getByPlaceholderText("5m"), { target: { value: "2m" } });
    expect(set).toHaveBeenCalledWith({
      retry: { enabled: true, initial_interval: "5s", max_elapsed_time: "2m" },
    });
  });

  it("hides the back-off times when retries are off", () => {
    render(<QueueRetry f={dest(false)} set={vi.fn()} />);
    expect(screen.queryByText("Give up after")).toBeNull();
  });
});

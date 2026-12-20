// Unmount each test's components inside act(). Preact runs the cleanup of
// an effect after paint; outside act() that can be after the test file
// ends and jsdom is gone ("window is not defined").
import { cleanup } from "@testing-library/preact";
import { act } from "preact/test-utils";

import { forgetAnswers } from "./lib/api";

afterEach(async () => {
  forgetAnswers();
  await act(() => {
    cleanup();
  });
});

// jsdom has no scrollIntoView; the Select list calls it.
Object.defineProperty(Element.prototype, "scrollIntoView", {
  value: () => undefined,
  configurable: true,
});

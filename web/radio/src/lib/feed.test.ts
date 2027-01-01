import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { Feed } from "./feed.svelte";

class FakeEventSource {
  static last: FakeEventSource;
  onopen = () => {};
  onerror = () => {};
  closed = false;
  constructor() { FakeEventSource.last = this; }
  addEventListener() {}
  close() { this.closed = true; }
}

let asked = 0;
let answers = true;

beforeEach(() => {
  vi.useFakeTimers();
  asked = 0;
  answers = true;
  vi.stubGlobal("EventSource", FakeEventSource);
  vi.stubGlobal("fetch", async (url: string) => {
    if (String(url).includes("now")) asked++;
    if (!answers) throw new Error("down");
    return { ok: true, status: 200, json: async () => ({ queue: [] }) };
  });
});
afterEach(() => { vi.useRealTimers(); vi.unstubAllGlobals(); });

test("a dropped push connection is polled for by one loop, until it is back", async () => {
  const feed = new Feed();
  const stop = feed.start();
  await vi.advanceTimersByTimeAsync(20_000);
  expect(asked).toBe(0);

  answers = false;
  FakeEventSource.last.onerror();
  FakeEventSource.last.onerror();
  FakeEventSource.last.onerror();
  await vi.advanceTimersByTimeAsync(10_000);
  expect(asked).toBe(3); // at once, then every five seconds
  expect(feed.offline).toBe(true);

  answers = true;
  await vi.advanceTimersByTimeAsync(5_000);
  expect(feed.offline).toBe(false);
  FakeEventSource.last.onopen();
  await vi.advanceTimersByTimeAsync(20_000);
  expect(asked).toBe(4);

  FakeEventSource.last.onerror();
  stop();
  await vi.advanceTimersByTimeAsync(20_000);
  expect(asked).toBe(5);
  expect(FakeEventSource.last.closed).toBe(true);
});

test("without EventSource it polls", async () => {
  vi.stubGlobal("EventSource", undefined);
  const stop = new Feed().start();
  await vi.advanceTimersByTimeAsync(5_000);
  expect(asked).toBe(2);
  stop();
});

import { afterEach, beforeEach, expect, test, vi } from "vitest";

const made: FakeHls[] = [];
class FakeHls {
  static isSupported = () => true;
  static Events = { FRAG_LOADED: "loaded", FRAG_BUFFERED: "buffered", ERROR: "error" };
  static ErrorTypes = { MEDIA_ERROR: "media", NETWORK_ERROR: "network" };
  destroyed = false;
  private on_: Record<string, (e: string, d: unknown) => void> = {};
  constructor() { made.push(this); }
  loadSource() {}
  attachMedia() {}
  on(event: string, f: (e: string, d: unknown) => void) { this.on_[event] = f; }
  destroy() { this.destroyed = true; }
  lose() { this.on_.error("error", { fatal: true, type: "network" }); }
}
vi.mock("hls.js/light", () => ({ default: FakeHls }));

/** The element: play() stays pending, and is refused when the page pauses it, as browsers do. */
class FakeAudio {
  paused = true;
  private refuse = (_: Error) => {};
  play() { this.paused = false; return new Promise<void>((_, no) => { this.refuse = no; }); }
  pause() { this.paused = true; this.refuse(new Error("interrupted")); }
  removeAttribute() {}
  load() {}
}

const running = () => made.filter((h) => !h.destroyed).length;

beforeEach(() => {
  vi.useFakeTimers();
  made.length = 0;
  vi.stubGlobal("Audio", FakeAudio);
  vi.stubGlobal("localStorage", { getItem: () => null, setItem: () => {} });
  vi.stubGlobal("fetch", async () => ({ ok: false }));
});
afterEach(() => { vi.useRealTimers(); vi.unstubAllGlobals(); });

async function playing() {
  const { LivePlayer } = await import("./player.svelte");
  const p = new LivePlayer("/live/radio.m3u8", false);
  p.start();
  return p;
}

test("a lost connection starts again by itself, once", async () => {
  const p = await playing();
  made[0].lose();
  await vi.advanceTimersByTimeAsync(1000);
  expect(p.playing).toBe(true);
  expect(running()).toBe(0);
  await vi.advanceTimersByTimeAsync(3000);
  expect(running()).toBe(1);
  p.stop();
});

test("Stop while it waits to reconnect stays stopped", async () => {
  const p = await playing();
  made[0].lose();
  await vi.advanceTimersByTimeAsync(1000);
  p.toggle();
  expect(p.playing).toBe(false);
  await vi.advanceTimersByTimeAsync(10_000);
  expect(p.playing).toBe(false);
  expect(running()).toBe(0);
});

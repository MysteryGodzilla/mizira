import { api, events } from "./api";
import type { NowPlaying } from "./types";

/** What the radio has on air and queued. One push connection carries both; polling stands in if it
 *  can't. The listener hears the stream some seconds behind this (Listen.svelte times that). */
export class Feed {
  now = $state<NowPlaying>({});
  queue = $state<string[]>([]);
  offline = $state(false);

  start(): () => void {
    let polling: ReturnType<typeof setInterval> | undefined;
    const refresh = async () => {
      try {
        this.now = await api.now();
        this.queue = (await api.queue()).queue;
        this.offline = false;
      } catch { this.offline = true; }
    };
    const up = () => { clearInterval(polling); polling = undefined; };
    const stop = events({
      now: (n) => { this.now = n; this.offline = false; },
      queue: (q) => { this.queue = q.queue; },
      up,
      down: () => {
        if (polling !== undefined) return;
        void refresh();
        polling = setInterval(refresh, 5000);
      },
    });
    return () => { stop(); up(); };
  }
}

import {beforeEach, describe, expect, it, vi} from "vitest";

const answers = vi.hoisted(() => new Map<string, (prefs: unknown) => void>());
vi.mock("$api/github.com/Vilsol/klados/internal/services/configservice.js", () => ({
  GetResolvedPrefs: vi.fn((ctx: string) => new Promise((resolve) => answers.set(ctx, resolve))),
  GetConfig: vi.fn().mockResolvedValue({}),
}));

import {preferencesStore} from "$lib/stores/preferences.svelte";
import {clusterStore} from "$lib/stores/cluster.svelte";

describe("resolved prefs of the viewed context", () => {
  beforeEach(() => {
    answers.clear();
    clusterStore.isReadOnly = false;
    clusterStore.permissions = {};
  });

  it("drops a late answer for the context viewed before", async () => {
    const a = preferencesStore.load("ka");
    const b = preferencesStore.load("kb");
    answers.get("kb")?.({readOnly: true});
    await b;
    answers.get("ka")?.({readOnly: false});
    await a;
    expect(preferencesStore.prefs.readOnly).toBe(true);
    expect(preferencesStore.forContext).toBe("kb");
  });

  it("allows no mutation on a context until its own prefs arrived", async () => {
    const a = preferencesStore.load("ka");
    answers.get("ka")?.({readOnly: false});
    await a;
    clusterStore.activeContext = "ka";
    expect(clusterStore.canMutate()).toBe(true);

    clusterStore.activeContext = "kb";
    const b = preferencesStore.load("kb");
    expect(clusterStore.canMutate()).toBe(false);
    answers.get("kb")?.({readOnly: false});
    await b;
    expect(clusterStore.canMutate()).toBe(true);
    clusterStore.activeContext = null;
  });

  // A failed load leaves writes off, says why, and retries until it answers.
  it("retries a failed load, with writes off and the reason known meanwhile", async () => {
    vi.useFakeTimers();
    try {
      const {GetResolvedPrefs} = await import("$api/github.com/Vilsol/klados/internal/services/configservice.js");
      vi.mocked(GetResolvedPrefs).mockRejectedValueOnce(new Error("connection reset"));
      clusterStore.activeContext = "kc";
      await preferencesStore.load("kc");
      expect(clusterStore.canMutate()).toBe(false);
      expect(preferencesStore.loadError).toBe("connection reset");

      await vi.advanceTimersByTimeAsync(1000);
      answers.get("kc")?.({readOnly: false});
      await vi.advanceTimersByTimeAsync(0);
      expect(preferencesStore.forContext).toBe("kc");
      expect(preferencesStore.loadError).toBeNull();
      expect(clusterStore.canMutate()).toBe(true);
    } finally {
      vi.useRealTimers();
      clusterStore.activeContext = null;
    }
  });

  // A new context's first retry waits the first delay, not where the
  // previous context's backoff had got to.
  it("starts the backoff again for another context", async () => {
    vi.useFakeTimers();
    try {
      const {GetResolvedPrefs} = await import("$api/github.com/Vilsol/klados/internal/services/configservice.js");
      const mocked = vi.mocked(GetResolvedPrefs);
      mocked.mockRejectedValueOnce(new Error("down")).mockRejectedValueOnce(new Error("down")).mockRejectedValueOnce(new Error("down"));
      await preferencesStore.load("kp");
      await vi.advanceTimersByTimeAsync(1000);
      await vi.advanceTimersByTimeAsync(2000);
      mocked.mockRejectedValueOnce(new Error("down"));
      await preferencesStore.load("kq");
      mocked.mockClear();
      await vi.advanceTimersByTimeAsync(1000);
      expect(GetResolvedPrefs).toHaveBeenCalledWith("kq");
      answers.get("kq")?.({readOnly: false});
      await vi.advanceTimersByTimeAsync(0);
    } finally {
      vi.useRealTimers();
    }
  });

  it("drops a pending retry once another context is loaded", async () => {
    vi.useFakeTimers();
    try {
      const {GetResolvedPrefs} = await import("$api/github.com/Vilsol/klados/internal/services/configservice.js");
      vi.mocked(GetResolvedPrefs).mockRejectedValueOnce(new Error("down"));
      await preferencesStore.load("kx");
      const other = preferencesStore.load("ky");
      answers.get("ky")?.({readOnly: true});
      await other;
      vi.mocked(GetResolvedPrefs).mockClear();
      await vi.advanceTimersByTimeAsync(60_000);
      expect(GetResolvedPrefs).not.toHaveBeenCalledWith("kx");
      expect(preferencesStore.forContext).toBe("ky");
    } finally {
      vi.useRealTimers();
    }
  });
});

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
});

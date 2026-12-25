import {flushSync} from "svelte";
import {afterEach, beforeEach, describe, expect, it, vi} from "vitest";

vi.mock("$api/github.com/Vilsol/klados/internal/services/appservice.js", async (original) => ({...(await original<object>()), GetRefusals: vi.fn()}));

import {GetRefusals} from "$api/github.com/Vilsol/klados/internal/services/appservice.js";
import {Rights} from "$lib/stores/rights.svelte";

describe("Rights", () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => vi.useRealTimers());

  it("asks again after a while for what is refused, and not for what is allowed", async () => {
    const no = {delete: "The cluster does not let you delete pods"};
    const ask = vi.mocked(GetRefusals).mockResolvedValue(no);
    let rights: Rights | undefined;
    const end = $effect.root(() => {
      rights = new Rights(() => ({context: "c", gvr: "core.v1.pods", objects: [{namespace: "a", name: "p"}], actions: ["delete"]}));
    });
    flushSync();
    await vi.advanceTimersByTimeAsync(50_000);
    expect([rights?.why("delete"), ask.mock.calls.length]).toEqual([no.delete, 1]);
    ask.mockResolvedValue({});
    await vi.advanceTimersByTimeAsync(30_000);
    expect([rights?.why("delete"), ask.mock.calls.length]).toEqual([undefined, 2]);
    await vi.advanceTimersByTimeAsync(600_000);
    expect(ask).toHaveBeenCalledTimes(2);
    end();
  });
});

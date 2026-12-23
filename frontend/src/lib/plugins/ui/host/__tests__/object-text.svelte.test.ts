import {expect, it, vi} from "vitest";
import {render} from "@testing-library/svelte";

vi.mock("$api/github.com/Vilsol/klados/internal/services/resourceservice.js", () => ({GetResourceRaw: vi.fn()}));

import {GetResourceRaw} from "$api/github.com/Vilsol/klados/internal/services/resourceservice.js";
import type {Shown} from "../HostObject.svelte";
import ObjectText from "../ObjectText.svelte";

it("reads an object again that could not be read, when its cluster is back", async () => {
  const shown = (recoveries: number) =>
    ({target: {context: "k1", gvr: "core.v1.configmaps", namespace: "ns", name: "cm"}, obj: {metadata: {resourceVersion: "1"}}, uid: "u1", status: {phase: "live"}, recoveries}) as unknown as Shown;
  const block = {language: "yaml"} as never;
  vi.mocked(GetResourceRaw).mockRejectedValueOnce(new Error('cluster "prod" is unreachable'));
  const {findByText, rerender, queryByText} = render(ObjectText, {props: {shown: shown(0), block}});
  await findByText(/is unreachable/);
  vi.mocked(GetResourceRaw).mockResolvedValue({kind: "ConfigMap", metadata: {name: "cm", resourceVersion: "1"}} as never);
  await rerender({shown: shown(1), block});
  await vi.waitFor(() => expect(queryByText(/is unreachable/)).toBeNull());
  expect(GetResourceRaw).toHaveBeenCalledTimes(2);
});

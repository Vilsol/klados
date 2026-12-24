import {expect, it, vi} from "vitest";
import {Events} from "@wailsio/runtime";
import {GetCapabilities} from "$api/github.com/Vilsol/klados/internal/services/appservice.js";

vi.mock("$api/github.com/Vilsol/klados/internal/services/appservice.js", () => ({GetCapabilities: vi.fn()}));

// The sign of a second klados must not stay when an answer from before the
// takeover comes last, or the event was said before anyone listened.
it("follows whether another klados has the settings", async () => {
  const answers: ((caps: unknown) => void)[] = [];
  vi.mocked(GetCapabilities).mockImplementation(() => new Promise((answer) => answers.push(answer)) as never);
  const said = new Map<string, () => void>();
  vi.mocked(Events.On).mockImplementation(((topic: string, cb: () => void) => {
    said.set(topic, cb);
    return () => undefined;
  }) as never);
  const {capabilitiesStore} = await import("$lib/stores/capabilities.svelte");
  answers[0]({second: true, mode: "desktop"});
  await vi.waitFor(() => expect(capabilitiesStore.second).toBe(true));

  said.get("events:open")?.();
  said.get("app:second")?.();
  answers[2]({second: false, mode: "desktop"});
  await vi.waitFor(() => expect(capabilitiesStore.second).toBe(false));
  answers[1]({second: true, mode: "desktop"});
  await new Promise((r) => setTimeout(r));
  expect(capabilitiesStore.second).toBe(false);
});

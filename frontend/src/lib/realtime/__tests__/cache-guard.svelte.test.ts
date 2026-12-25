// Defence in depth behind the YAML fix: UpdateResourceRaw (a full replace) refuses
// an object that is, or was edited from, the realtime cache's stripped copy.

import {EditorView} from "@codemirror/view";
import {fireEvent, render, waitFor} from "@testing-library/svelte";
import {afterEach, describe, expect, it, vi} from "vitest";

const transport = vi.hoisted(() => ({
  updateResourceRaw: vi.fn(),
}));

vi.mock("$lib/transport/clients", () => ({
  resource: {updateResourceRaw: transport.updateResourceRaw},
  fromJsonBytes: (b: unknown) => b,
  toJsonBytes: (o: unknown) => o,
}));

const {UpdateResourceRaw} = await import("$api/github.com/Vilsol/klados/internal/services/resourceservice.js");
const {CACHED_SAVE_REFUSED, fromCache, markCached} = await import("../cache-marks");
const {YAMLEditor} = await import("@klados/ui");

afterEach(() => {
  vi.clearAllMocks();
});

function secret() {
  return {
    apiVersion: "v1",
    kind: "Secret",
    metadata: {name: "creds", namespace: "default", resourceVersion: "7", labels: {app: "web"}},
    data: {password: ""},
  };
}

describe("cache marks", () => {
  it("follow shallow copies and Svelte state, never JSON or a deep copy", () => {
    const cached = markCached(secret());
    expect(fromCache(cached)).toBe(true);
    expect(fromCache(cached.data)).toBe(true);
    expect(fromCache({...cached, metadata: {name: "creds"}})).toBe(true);
    expect(fromCache({spec: {template: cached.metadata}})).toBe(true);
    expect(JSON.stringify(cached)).toBe(JSON.stringify(secret()));
    expect(fromCache(JSON.parse(JSON.stringify(cached)))).toBe(false);
    expect(fromCache(secret())).toBe(false);
    expect(fromCache(undefined)).toBe(false);

    const tabs = $state([{obj: cached as Record<string, unknown>}]);
    expect(fromCache(tabs[0]?.obj)).toBe(true);
  });
});

describe("UpdateResourceRaw", () => {
  it("refuses an object from the cache, or one edited from it, without sending anything", async () => {
    const cached = markCached(secret());
    await expect(UpdateResourceRaw("ctx", "core.v1.secrets", "default", cached)).rejects.toThrow(CACHED_SAVE_REFUSED);
    await expect(UpdateResourceRaw("ctx", "core.v1.secrets", "default", {...cached, metadata: {...cached.metadata, labels: {}}})).rejects.toThrow(CACHED_SAVE_REFUSED);
    await expect(UpdateResourceRaw("ctx", "core.v1.secrets", "default", secret(), cached)).rejects.toThrow(CACHED_SAVE_REFUSED);
    expect(transport.updateResourceRaw).not.toHaveBeenCalled();
  });

  it("sends an object read from the API server", async () => {
    transport.updateResourceRaw.mockResolvedValue({resultJson: {ok: true}});
    await expect(UpdateResourceRaw("ctx", "core.v1.secrets", "default", secret(), secret())).resolves.toEqual({ok: true});
    expect(transport.updateResourceRaw).toHaveBeenCalledWith({context: "ctx", gvr: "core.v1.secrets", namespace: "default", objectJson: secret()});
  });

  it("refuses a YAML edit that started from a cached object, whatever host wired the editor", async () => {
    const onNotify = vi.fn();
    const {container} = render(YAMLEditor, {
      obj: markCached(secret()),
      ctxName: "ctx",
      gvr: "core.v1.secrets",
      namespace: "default",
      name: "creds",
      onNotify,
      onSave: (c: string, g: string, ns: string, parsed: Record<string, unknown>, base: Record<string, unknown>) => UpdateResourceRaw(c, g, ns, parsed, base).then((r) => r ?? null),
    });
    await fireEvent.click([...container.querySelectorAll("button")].find((b) => b.textContent?.trim() === "Edit") as HTMLElement);
    const el = container.querySelector(".cm-editor");
    const view = el ? EditorView.findFromDOM(el as HTMLElement) : null;
    if (!view) {
      throw new Error("no editor");
    }
    const from = view.state.doc.toString().indexOf("app: web");
    view.dispatch({changes: {from, to: from + "app: web".length, insert: "app: web2"}});
    await fireEvent.click([...container.querySelectorAll("button")].find((b) => b.textContent?.trim() === "Save") as HTMLElement);
    await waitFor(() => expect(onNotify).toHaveBeenCalledWith(CACHED_SAVE_REFUSED, "error"));
    expect(transport.updateResourceRaw).not.toHaveBeenCalled();
  });
});

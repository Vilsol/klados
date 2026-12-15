import {afterEach, beforeEach, describe, expect, it, vi} from "vitest";

vi.mock("codemirror-json-schema", () => ({stateExtensions: () => [], handleRefresh: () => []}));
vi.mock("codemirror-json-schema/yaml", () => ({yamlSchemaLinter: () => [], yamlSchemaHover: () => [], yamlSchema: () => []}));
vi.mock("codemirror-yaml-completion", () => ({yamlSchemaCompletion: () => []}));
vi.mock("$lib/stores/capabilities.svelte", () => ({capabilitiesStore: {nativeDialogs: true}}));

import {notificationStore} from "$lib/stores/notification.svelte";
import {CONTEXT_GONE_MESSAGE} from "$lib/utils/errors";
import {exportView} from "../download";

describe("exportView on desktop", () => {
  const success = vi.spyOn(notificationStore, "success");
  let saved: Record<string, unknown> = {};

  beforeEach(() => {
    success.mockClear();
    vi.stubGlobal("fetch", vi.fn(async () => new Response(JSON.stringify(saved), {status: 200})));
  });
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("names skipped, metadata-only and the details state next to the path", async () => {
    saved = {path: "/tmp/secrets.yaml", skipped: 2, partial: 900, details: "ERROR"};
    await exportView("{}", "yaml");
    expect(success).toHaveBeenCalledWith("Saved to /tmp/secrets.yaml (2 skipped, 900 metadata only, details error)");
  });

  it("says how many Secrets had their values redacted", async () => {
    saved = {path: "/tmp/secrets.yaml", skipped: 0, partial: 3, redacted: 12};
    await exportView(JSON.stringify({context: "kind", gvr: "core.v1.secrets"}), "yaml");
    expect(success).toHaveBeenCalledWith("Saved to /tmp/secrets.yaml (values of 12 Secrets redacted, 3 metadata only)");
  });

  it("names ConfigMaps for redacted binary values, in the singular for one", async () => {
    saved = {path: "/tmp/cms.yaml", redacted: 1};
    await exportView(JSON.stringify({context: "kind", gvr: "core.v1.configmaps"}), "yaml");
    expect(success).toHaveBeenCalledWith("Saved to /tmp/cms.yaml (binary values of 1 ConfigMap redacted)");
  });

  it("says nothing extra for a complete export", async () => {
    saved = {path: "/tmp/pods.json", skipped: 0, partial: 0, redacted: 0};
    await exportView("{}", "json");
    expect(success).toHaveBeenCalledWith("Saved to /tmp/pods.json");
  });
});

describe("exportView failures", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("never shows the id of a context that is no longer loaded", async () => {
    const error = vi.spyOn(notificationStore, "error");
    vi.stubGlobal("fetch", vi.fn(async () => new Response('context "k3f2a91c04e" is not loaded\n', {status: 404})));
    await exportView(JSON.stringify({context: "k3f2a91c04e", gvr: "core.v1.pods"}), "yaml");
    expect(error).toHaveBeenCalledWith("Export failed", CONTEXT_GONE_MESSAGE);
  });
});

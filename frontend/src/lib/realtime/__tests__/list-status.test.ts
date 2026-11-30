import {create} from "@bufbuild/protobuf";
import {describe, expect, it} from "vitest";
import {ErrorCode, SourceState, SubErrorSchema, ViewStatusSchema} from "../../../gen/klados/v1/realtime_pb";
import {computingRows, listStatus} from "../list-status";

const live = create(ViewStatusSchema, {state: SourceState.LIVE});

describe("listStatus", () => {
  it("puts the connection before the view's own state", () => {
    expect(listStatus("connecting", undefined, undefined, false)).toMatchObject({phase: "connecting", stale: false});
    expect(listStatus("connecting", live, undefined, true)).toMatchObject({phase: "reconnecting", stale: true, blocking: false});
    expect(listStatus("reconnecting", live, undefined, false)).toMatchObject({phase: "reconnecting", stale: true});
    expect(listStatus("failed", live, undefined, true)).toMatchObject({phase: "failed", stale: true, blocking: true});
    expect(listStatus("closed", live, undefined, true)).toMatchObject({phase: "failed", blocking: true});
    expect(listStatus("live", live, undefined, true)).toMatchObject({phase: "live", stale: false});
  });

  it("a SubError wins over everything and keeps its message", () => {
    const err = create(SubErrorSchema, {code: ErrorCode.RESOURCE_EXHAUSTED, message: "64 views"});
    expect(listStatus("live", live, err, true)).toMatchObject({phase: "failed", message: "64 views", blocking: true});
  });

  it("shows load progress, of how many when known, and falls back to an older server's synced", () => {
    const syncing = (init: {loaded?: number; expected?: number; synced?: number}) =>
      listStatus("live", create(ViewStatusSchema, {state: SourceState.SYNCING, ...init}), undefined, false);
    expect(syncing({}).label).toBe("Syncing…");
    expect(syncing({synced: 40}).progress).toBeUndefined();
    expect(syncing({synced: 40})).toMatchObject({label: "Syncing 40 objects…"});
    expect(syncing({loaded: 512, synced: 600})).toMatchObject({label: "Syncing 512 objects…"});
    expect(syncing({loaded: 300, expected: 1159})).toMatchObject({label: `Syncing 300 of ${(1159).toLocaleString()}`, progress: 300 / 1159});
    expect(syncing({loaded: 1200, expected: 1159}).progress).toBe(1);
  });

  it("tells derived-cell computation from a cluster sync", () => {
    expect(computingRows(create(ViewStatusSchema, {state: SourceState.SYNCING, message: "computing 1 row"}))).toBe(1);
    expect(computingRows(create(ViewStatusSchema, {state: SourceState.SYNCING, message: "Syncing", synced: 5}))).toBeUndefined();
    expect(computingRows(create(ViewStatusSchema, {state: SourceState.LIVE, message: "computing 3 rows"}))).toBeUndefined();
  });
});

describe("listStatus with load_details", () => {
  const status = (init: Parameters<typeof create<typeof ViewStatusSchema>>[1]) => create(ViewStatusSchema, init);

  it("shows the full sweep's progress once the rows are complete", () => {
    const s = status({state: SourceState.LIVE, detailsPending: 6000, detailsLoaded: 4000});
    expect(listStatus("live", s, undefined, true, true)).toMatchObject({
      phase: "live",
      label: `Loading details ${(4000).toLocaleString()} of ${(10000).toLocaleString()}`,
      progress: 0.4,
      details: "loading",
      stale: false,
    });
    expect(listStatus("live", status({state: SourceState.PARTIAL, message: "Showing 3 of 40 namespaces", detailsPending: 1, detailsLoaded: 1}), undefined, true, true)).toMatchObject({
      phase: "partial",
      label: "Partial · Loading details 1 of 2",
      message: expect.stringContaining("Showing 3 of 40 namespaces"),
    });
  });

  it("keeps the metadata sweep's own syncing status", () => {
    const s = status({state: SourceState.SYNCING, loaded: 300, expected: 1000, detailsPending: 300});
    expect(listStatus("live", s, undefined, true, true)).toEqual(listStatus("live", s, undefined, true));
    expect(listStatus("live", s, undefined, true, true)).toMatchObject({phase: "syncing", label: `Syncing 300 of ${(1000).toLocaleString()}`});
  });

  it("says details are not loaded when they wait for demand", () => {
    const s = status({state: SourceState.LIVE, detailsPending: 50, detailsOnDemand: true});
    expect(listStatus("live", s, undefined, true, true)).toMatchObject({phase: "live", label: "Details not loaded", details: "on-demand", progress: undefined});
  });

  it("says why details do not arrive instead of showing progress forever", () => {
    const s = status({state: SourceState.LIVE, detailsPending: 50, detailsLoaded: 10, detailsState: SourceState.ERROR, detailsMessage: "the server is busy"});
    expect(listStatus("live", s, undefined, true, true)).toMatchObject({phase: "live", label: "Details failing", message: expect.stringContaining("the server is busy"), details: "trouble", progress: undefined});
    expect(listStatus("live", status({state: SourceState.LIVE, detailsState: SourceState.FORBIDDEN}), undefined, true, true)).toMatchObject({label: "Details forbidden", details: "trouble"});
    expect(listStatus("live", status({state: SourceState.LIVE, detailsState: SourceState.INVALID_QUERY}), undefined, true, true)).toMatchObject({label: "Details not loading"});
  });

  it("tells a CEL filter waiting for details from a sync", () => {
    const s = status({state: SourceState.SYNCING, message: "Filter waits for details: 4000 of 10000", detailsPending: 6000, detailsLoaded: 4000});
    expect(listStatus("live", s, undefined, true, true)).toMatchObject({
      phase: "computing",
      label: `Filter waits for details ${(4000).toLocaleString()} of ${(10000).toLocaleString()}`,
      progress: 0.4,
      details: "loading",
    });
  });

  it("changes nothing for an older server or without details", () => {
    const s = status({state: SourceState.LIVE, detailsPending: 5, detailsOnDemand: true, message: "Filter waits for details: 1 of 2"});
    expect(listStatus("live", s, undefined, true, false)).toEqual(listStatus("live", s, undefined, true));
    expect(listStatus("live", s, undefined, true).label).toBe("Live");
    expect(listStatus("live", status({state: SourceState.LIVE}), undefined, true, true)).toEqual(listStatus("live", status({state: SourceState.LIVE}), undefined, true));
  });
});

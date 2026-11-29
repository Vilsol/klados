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

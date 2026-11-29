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

  it("tells derived-cell computation from a cluster sync", () => {
    expect(computingRows(create(ViewStatusSchema, {state: SourceState.SYNCING, message: "computing 1 row"}))).toBe(1);
    expect(computingRows(create(ViewStatusSchema, {state: SourceState.SYNCING, message: "Syncing", synced: 5}))).toBeUndefined();
    expect(computingRows(create(ViewStatusSchema, {state: SourceState.LIVE, message: "computing 3 rows"}))).toBeUndefined();
  });
});

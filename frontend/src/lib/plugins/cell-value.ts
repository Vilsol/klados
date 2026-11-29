import {timestampMs} from "@bufbuild/protobuf/wkt";
import type {Cell} from "../../gen/klados/v1/realtime_pb";
import {cellJson} from "$lib/realtime/cells";

/** A cell as the JS value a plugin component receives: timestamps as ISO strings, json parsed, null and states as undefined. */
export function cellValue(cell: Cell | undefined): unknown {
  const v = cell?.v;
  switch (v?.case) {
    case "s":
    case "d":
    case "b":
      return v.value;
    case "i":
      return Number(v.value);
    case "t":
      return new Date(timestampMs(v.value)).toISOString();
    case "json":
      return cellJson(cell);
    default:
      return;
  }
}

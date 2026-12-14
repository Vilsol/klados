import {describe, expectTypeOf, it} from "vitest";
import type {DetailTabProps, KubernetesObject, ListColumnProps, WatchEvent} from "../../../../../sdk/js/src/types";

// Compile-time checks of the JavaScript plugin SDK, enforced by `pnpm check`.
describe("@klados/plugin-sdk types", () => {
  it("objects plugins read carry no plugin output", () => {
    expectTypeOf<KubernetesObject["plugins"]>().toBeUnknown();
    expectTypeOf<DetailTabProps["resource"]>().toEqualTypeOf<KubernetesObject>();
    expectTypeOf<NonNullable<WatchEvent["object"]>>().toEqualTypeOf<KubernetesObject>();
  });

  it("list cells carry plugin output as value and inputs", () => {
    type Props = ListColumnProps<number, {readiness?: string}>;
    expectTypeOf<Props["value"]>().toEqualTypeOf<number | undefined>();
    expectTypeOf<Props["inputs"]>().toEqualTypeOf<{readiness?: string}>();
  });
});

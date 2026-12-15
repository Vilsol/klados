import {describe, expect, it} from "vitest";
import {render, screen} from "@testing-library/svelte";
import ContextKeyed from "../ContextKeyed.svelte";
import RoutePageStub, {pageLifecycle} from "$lib/__tests__/stubs/RoutePageStub.svelte";

describe("ContextKeyed", () => {
  it("remounts the page when the context changes, not when other params do", async () => {
    pageLifecycle.length = 0;
    const {rerender} = render(ContextKeyed, {props: {page: RoutePageStub, params: {ctx: "k1", gvr: "core.v1.pods"}}});
    expect(screen.getByTestId("page-stub").textContent).toBe("k1/core.v1.pods");

    await rerender({page: RoutePageStub, params: {ctx: "k1", gvr: "apps.v1.deployments"}});
    expect(screen.getByTestId("page-stub").textContent).toBe("k1/apps.v1.deployments");
    expect(pageLifecycle).toEqual(["mount k1"]);

    await rerender({page: RoutePageStub, params: {ctx: "k2", gvr: "apps.v1.deployments"}});
    expect(screen.getByTestId("page-stub").textContent).toBe("k2/apps.v1.deployments");
    expect(pageLifecycle).toEqual(["mount k1", "destroy", "mount k2"]);
  });
});

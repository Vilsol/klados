import {screen, waitFor} from "@testing-library/svelte";
import {describe, expect, it, vi} from "vitest";
import {openPortForward} from "../port-forward";

vi.mock("$api/github.com/Vilsol/klados/internal/services/portforwardservice.js", () => ({StartForward: vi.fn(), ListForwards: vi.fn(async () => [])}));

describe("openPortForward", () => {
  it("opens the app's dialog for the target and port, which takes itself away", async () => {
    await openPortForward("k1", {target: {gvr: "core.v1.services", namespace: "shop", name: "web"}, port: 8080});
    const body = document.body.textContent;
    expect(body).toContain("web");
    expect(body).toContain("8080");
    screen.getByRole("button", {name: /cancel/i}).click();
    await waitFor(() => expect(document.body.textContent).not.toContain("8080"));
  });
});

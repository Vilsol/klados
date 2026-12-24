import {render, screen} from "@testing-library/svelte";
import {afterEach, describe, expect, it, vi} from "vitest";
import LicenceSettings from "../LicenceSettings.svelte";

const answer = (body: string, type: string, status = 200) =>
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => new Response(body, {status, headers: {"Content-Type": type}})),
  );

describe("the licences in the settings", () => {
  afterEach(() => vi.unstubAllGlobals());

  it("are the text that the build has", async () => {
    answer("Software of others in klados", "text/plain; charset=utf-8");
    render(LicenceSettings);
    expect(await screen.findByText("Software of others in klados")).toBeTruthy();
    expect(fetch).toHaveBeenCalledWith("third-party-notices.txt");
  });

  it("are said to be missing where the server has the app's page for every path, or nothing", async () => {
    answer("<html></html>", "text/html");
    const {unmount} = render(LicenceSettings);
    expect(await screen.findByText(/This build has no list/)).toBeTruthy();
    unmount();
    answer("not found", "text/plain", 404);
    render(LicenceSettings);
    expect(await screen.findByText(/This build has no list/)).toBeTruthy();
  });
});

import {describe, it, expect, vi, beforeEach} from "vitest";
import {render, screen, fireEvent} from "@testing-library/svelte";

const SetContainerStateColors = vi.fn().mockResolvedValue(undefined);

vi.mock("$api/github.com/Vilsol/klados/internal/services/configservice.js", () => ({
  SetAccentColor: vi.fn().mockResolvedValue(undefined),
  SetCompactRows: vi.fn().mockResolvedValue(undefined),
  SetContextualAutocomplete: vi.fn().mockResolvedValue(undefined),
  SetContainerStateColors: (...args: unknown[]) => SetContainerStateColors(...args),
}));

import AppearanceSettings from "../AppearanceSettings.svelte";
import {preferencesStore} from "$lib/stores/preferences.svelte";

// Anchored: the Creating description mentions "starting up", so an unanchored
// /starting/ would match two labels.
function colorInput(state: "Creating" | "Starting" | "Healthy"): HTMLInputElement {
  return screen.getByLabelText(new RegExp(`^${state}`)) as HTMLInputElement;
}

describe("AppearanceSettings container state colors", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    preferencesStore.prefs.containerStateColors = undefined;
  });

  it("labels each state with what it means, not just its name", () => {
    render(AppearanceSettings);
    expect(screen.getByText(/pulling image, container starting up/i)).toBeTruthy();
    expect(screen.getByText(/running, not yet passing readiness/i)).toBeTruthy();
    expect(screen.getByText(/running and ready/i)).toBeTruthy();
  });

  it("seeds inputs from stored prefs", () => {
    preferencesStore.prefs.containerStateColors = {
      creating: "#111111",
      starting: "#222222",
      healthy: "#333333",
    };
    render(AppearanceSettings);
    expect(colorInput("Creating").value).toBe("#111111");
    expect(colorInput("Starting").value).toBe("#222222");
    expect(colorInput("Healthy").value).toBe("#333333");
  });

  it("falls back to the stylesheet defaults when nothing is stored", () => {
    render(AppearanceSettings);
    expect(colorInput("Creating").value).toBe("#f59e0b");
    expect(colorInput("Starting").value).toBe("#9575cd");
    expect(colorInput("Healthy").value).toBe("#22c55e");
  });

  it("persists only the edited hue, leaving the others unset", async () => {
    render(AppearanceSettings);
    await fireEvent.input(colorInput("Healthy"), {target: {value: "#00ff00"}});

    expect(SetContainerStateColors).toHaveBeenCalledWith({
      creating: "",
      starting: "",
      healthy: "#00ff00",
    });
  });

  it("resets every hue back to empty so the stylesheet default applies", async () => {
    preferencesStore.prefs.containerStateColors = {
      creating: "#111111",
      starting: "#222222",
      healthy: "#333333",
    };
    render(AppearanceSettings);

    await fireEvent.click(screen.getByRole("button", {name: /reset container state colou?rs/i}));

    expect(SetContainerStateColors).toHaveBeenCalledWith({
      creating: "",
      starting: "",
      healthy: "",
    });
    expect(colorInput("Healthy").value).toBe("#22c55e");
  });

  it("offers no control for the failure or inactive states", () => {
    render(AppearanceSettings);
    const colors = screen.getAllByDisplayValue(/^#/).filter(
      (el) => (el as HTMLInputElement).type === "color",
    );
    // three container states plus the accent color picker
    expect(colors.length).toBe(4);
  });
});

import {expect, it} from "vitest";
import {render, screen} from "@testing-library/svelte";
import ShortcutHelpDialog from "$lib/components/ShortcutHelpDialog.svelte";
import {shortcutStore} from "$lib/stores/shortcuts.svelte";

it("says that a shortcut has no keys instead of drawing an empty key", () => {
  shortcutStore.register({id: "volume", keys: "", description: "Browse volume", category: "Resources", action: () => undefined});
  render(ShortcutHelpDialog, {open: true});
  expect(screen.getByText("Browse volume").parentElement?.textContent).toContain("not set");
  shortcutStore.unregister("volume");
});

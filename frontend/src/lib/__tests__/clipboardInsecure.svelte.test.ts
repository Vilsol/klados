import {describe, it, expect, vi, beforeEach, afterEach} from "vitest";
import {render, screen, fireEvent, waitFor, cleanup} from "@testing-library/svelte";
import {CopyableValue, YAMLEditor, notificationStore} from "@klados/ui";

// A page served over plain HTTP: no async Clipboard API, and a copy command
// that, as in WebKit, does nothing unless something is selected, in which
// case it copies the selection.
function insecureClipboard(): {text: string | null} {
  const clipboard: {text: string | null} = {text: null};
  Object.defineProperty(navigator, "clipboard", {value: undefined, configurable: true});
  document.execCommand = vi.fn((command: string) => {
    const el = document.activeElement;
    if (command !== "copy" || !(el instanceof HTMLTextAreaElement) || el.selectionStart === el.selectionEnd) {
      return false;
    }
    const event = new Event("copy", {bubbles: true, cancelable: true});
    el.dispatchEvent(event);
    if (!event.defaultPrevented) {
      clipboard.text = el.value.slice(el.selectionStart, el.selectionEnd);
    }
    return true;
  });
  return clipboard;
}

let clipboard: {text: string | null};

beforeEach(() => {
  clipboard = insecureClipboard();
  notificationStore.notifications = [];
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe("copy over plain HTTP", () => {
  it("copy-on-click values", async () => {
    render(CopyableValue, {props: {value: "my-pod"}});

    await fireEvent.click(screen.getByTitle("my-pod"));

    expect(clipboard.text).toBe("my-pod");
  });

  it("the YAML view's Copy button", async () => {
    const onNotify = vi.fn();
    render(YAMLEditor, {
      props: {obj: {kind: "ConfigMap", metadata: {name: "cm"}}, ctxName: "ctx", gvr: "core.v1.configmaps", namespace: "default", name: "cm", onNotify},
    });

    await fireEvent.click(screen.getByText("Copy"));

    await waitFor(() => expect(onNotify).toHaveBeenCalledWith("Copied YAML to clipboard", "success"));
    expect(clipboard.text).toContain("name: cm");
  });

  it("an error toast's Copy action", () => {
    notificationStore.error("Failed", "details");

    notificationStore.notifications[0].actions?.[0].onClick();

    expect(clipboard.text).toBe("Failed\ndetails");
  });

  it("gives focus back to where it was", async () => {
    const input = document.createElement("input");
    document.body.appendChild(input);
    input.focus();
    render(CopyableValue, {props: {value: "x"}});

    await fireEvent.click(screen.getByTitle("x"));

    expect(clipboard.text).toBe("x");
    expect(document.activeElement).toBe(input);
    expect(document.querySelectorAll("textarea")).toHaveLength(0);
    input.remove();
  });
});

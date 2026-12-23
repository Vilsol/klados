import {fireEvent, within} from "@testing-library/svelte";
import {tick} from "svelte";
import {expect} from "vitest";

// The keyboard scripts of the conformance suite (keys.txt, PLUGIN_UI.md 14.5). A
// line is a key and, if given, the role and name of what has the focus after it;
// "Tab*" is Tab until that has it. jsdom moves no focus with Tab: this does. The
// name of a radio button may begin with that of its group.

const STOPS = "a[href], button, input, select, textarea, [tabindex]";
const LINE = /^(\S+?)(\*?)(?: (\w+) "(.*)")?$/;

function next(root: HTMLElement): void {
  const stops = [...root.querySelectorAll<HTMLElement>(STOPS)].filter((e) => e.tabIndex >= 0 && !e.hasAttribute("disabled") && !e.closest("[hidden], [inert]"));
  stops[(stops.indexOf(document.activeElement as HTMLElement) + 1) % stops.length]?.focus();
}

export async function play(script: string, root: HTMLElement): Promise<void> {
  for (const line of script.split("\n").filter((l) => l && !l.startsWith("#"))) {
    const [, key, until, role, name] = LINE.exec(line) ?? [];
    expect(key, `not a line of a keyboard script: ${line}`).toBeTruthy();
    const there = () => !role || within(root).queryAllByRole(role, {name: (n) => n === name || n.endsWith(` ${name}`)}).includes(document.activeElement as HTMLElement);
    for (let i = 0; i < (until ? 200 : 1) && !(until && there()); i++) {
      if (key === "Tab") {
        next(root);
      } else {
        const on = document.activeElement as HTMLElement;
        if ((await fireEvent.keyDown(on, {key: key === "Space" ? " " : key})) && (key === "Enter" || key === "Space") && on.matches("button")) {
          on.click();
        }
      }
      await tick();
    }
    expect(there(), `after "${line}" the focus is on ${document.activeElement?.outerHTML.slice(0, 200)}`).toBe(true);
  }
}

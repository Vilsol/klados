import {fireEvent, render, within} from "@testing-library/svelte";
import {tick} from "svelte";
import {afterEach, describe, expect, it, vi} from "vitest";
import type {Value as V} from "../../model";
import {FIXTURE_NOW, VALUE_FIXTURES} from "../fixtures";
import {absoluteTime, secretStart} from "../format";
import Value from "../Value.svelte";

const fx = (id: string) => {
  const f = VALUE_FIXTURES.find((x) => x.id === id);
  if (!f) {
    throw new Error(`no fixture ${id}`);
  }
  return f;
};
const draw = (id: string, extra: Record<string, unknown> = {}) => {
  const r = render(Value, {value: fx(id).value, now: FIXTURE_NOW, name: fx(id).name, points: fx(id).points, ...extra});
  return {...r, ...within(r.container)};
};
const words = (n: number, unit: Intl.RelativeTimeFormatUnit) => new Intl.RelativeTimeFormat(undefined, {numeric: "always"}).format(n, unit);

/** Reachable by Tab: a native control, not disabled, not taken out of the order. */
function tabbable(el: HTMLElement) {
  expect(["BUTTON", "A"]).toContain(el.tagName);
  expect(el.tabIndex).toBeGreaterThanOrEqual(0);
  el.focus();
  expect(document.activeElement).toBe(el);
}

afterEach(() => {
  vi.useRealTimers();
});

describe("text", () => {
  it("truncates to one line by default and keeps the whole text as tooltip and name", () => {
    const {container} = draw("text-mono");
    const span = container.querySelector("span") as HTMLElement;
    expect(span.className).toContain("truncate");
    expect(span.className).toContain("font-mono");
    expect(span.title).toBe("registry.example.com/team/app@sha256:0f3c");
    expect(span.textContent).toBe("registry.example.com/team/app@sha256:0f3c");
  });

  it("wraps with maxLines 0 and clamps with more", () => {
    expect(draw("text-wrap").container.querySelector("span")?.className).toContain("whitespace-pre-wrap");
    const clamp = draw("text-clamp").container.querySelector("span") as HTMLElement;
    expect(clamp.style.getPropertyValue("-webkit-line-clamp")).toBe("2");
  });

  it("draws a tone as a class and the tooltip as title", () => {
    expect(draw("text-tone").container.querySelector("span")?.className).toContain("text-warning");
    expect(draw("text-tooltip").container.querySelector("span")?.title).toBe("Pod IP");
  });

  it("onClick makes it a button that reports the action; without a handler it stays text", () => {
    const onaction = vi.fn();
    const {getByRole} = draw("text-click", {onaction});
    const btn = getByRole("button", {name: "web-0"});
    tabbable(btn);
    btn.click();
    expect(onaction).toHaveBeenCalledWith(expect.objectContaining({kind: "open", id: "open"}));
    expect(draw("text-click").queryByRole("button")).toBeNull();
  });

  it("copy draws a named copy button", () => {
    const oncopy = vi.fn();
    const {getByRole} = draw("text-copy", {oncopy});
    const btn = getByRole("button", {name: "Copy 10.0.0.12"});
    tabbable(btn);
    btn.click();
    expect(oncopy).toHaveBeenCalledWith("10.0.0.12");
    expect(draw("text-copy").queryByRole("button")).toBeNull();
  });
});

describe("badge", () => {
  it("draws a pill in the tone's classes with the text as content", () => {
    const cases: [string, string][] = [
      ["badge", "bg-success/20 text-success border-success/30"],
      ["badge-none", "bg-muted/10 text-fg border-border"],
      ["badge-neutral", "bg-muted/20 text-muted border-muted/30"],
      ["badge-warn", "bg-warning/20 text-warning border-warning/30"],
      ["badge-error", "bg-destructive/20 text-destructive border-destructive/30"],
      ["badge-info", "bg-accent/20 text-accent border-accent/30"],
    ];
    for (const [id, cls] of cases) {
      const span = draw(id).container.querySelector("span") as HTMLElement;
      expect(span.className).toBe(`inline-block max-w-full px-1.5 py-0.5 text-xs rounded border ${cls}`);
      expect(span.textContent).toBe((fx(id).value as {text: string}).text);
    }
    expect(draw("badge-error").container.querySelector("span")?.title).toBe("Back-off pulling image");
  });

  it("dot draws a decorative dot before the text", () => {
    const {container} = draw("badge-dot");
    const dot = container.querySelector("[aria-hidden=true]") as HTMLElement;
    expect(dot.className).toContain("bg-success");
    expect(container.textContent).toBe("Healthy");
  });
});

describe("time", () => {
  it("relative: 'ago' outside tables, bare in tables, 'in' for the future; full words as name, absolute as tooltip", () => {
    const past = draw("time").container.querySelector("time") as HTMLElement;
    expect(past.textContent).toBe("3d ago");
    expect(past.getAttribute("datetime")).toBe("2026-11-28T12:00:00Z");
    expect(past.getAttribute("aria-label")).toBe(words(-3, "day"));
    expect(past.title).toBe(absoluteTime("2026-11-28T12:00:00Z"));
    expect(draw("time", {table: true}).container.querySelector("time")?.textContent).toBe("3d");
    expect(draw("time", {table: true}).container.querySelector("time")?.className).toBe("text-muted");
    const future = draw("time-future").container.querySelector("time") as HTMLElement;
    expect(future.textContent).toBe("in 29d");
    expect(future.getAttribute("aria-label")).toBe(words(29, "day"));
    expect(future.className).toBe("text-success");
  });

  it("reads under a minute ahead as now (clock skew), keeping the name and tooltip truthful", () => {
    const at = "2026-12-01T12:00:30Z";
    const r = render(Value, {value: {t: "time", at}, now: FIXTURE_NOW, table: true});
    const el = r.container.querySelector("time") as HTMLElement;
    expect(el.textContent).toBe("0s");
    expect(el.getAttribute("aria-label")).toBe(words(30, "second"));
    expect(el.title).toBe(absoluteTime(at));
  });

  it("absolute, date and both", () => {
    expect(draw("time-absolute").container.querySelector("time")?.textContent).toBe(absoluteTime("2026-11-28T12:00:00Z"));
    expect(draw("time-date").container.querySelector("time")?.textContent).toBe(
      new Intl.DateTimeFormat(undefined, {dateStyle: "medium"}).format(Date.parse("2026-11-28T12:00:00Z")),
    );
    const both = draw("time-both").container.querySelector("time") as HTMLElement;
    expect(both.textContent).toBe(`3d ago (${absoluteTime("2026-11-28T12:00:00Z")})`);
  });

  it("follows the parent's clock", async () => {
    const r = render(Value, {value: {t: "time", at: "2026-12-01T11:59:00Z"}, now: FIXTURE_NOW});
    expect(r.container.textContent).toBe("1m ago");
    await r.rerender({value: {t: "time", at: "2026-12-01T11:59:00Z"}, now: FIXTURE_NOW + 3_600_000});
    expect(r.container.textContent).toBe("1h ago");
  });

  it("ticks on the shared clock without one", async () => {
    vi.useFakeTimers({now: FIXTURE_NOW});
    const r = render(Value, {value: {t: "time", at: "2026-12-01T11:59:50Z"}});
    expect(r.container.textContent).toBe("10s ago");
    await vi.advanceTimersByTimeAsync(5000);
    expect(r.container.textContent).toBe("15s ago");
    r.unmount();
  });
});

describe("duration", () => {
  it("draws a fixed duration's text and counts a live one", async () => {
    expect(draw("duration").container.textContent).toBe("10m");
    expect(draw("duration-since").container.textContent).toBe("4m12s");
    expect(draw("duration-until").container.textContent).toBe("2h");
    const r = draw("duration-since");
    await r.rerender({value: fx("duration-since").value, now: FIXTURE_NOW + 8000});
    expect(r.container.textContent).toBe("4m20s");
  });
});

describe("number, quantity and bool", () => {
  it("draws the host's text", () => {
    expect(draw("number").container.textContent).toBe("1,234");
    expect(draw("number-unit").container.querySelector("span")?.className).toContain("text-warning");
    const q = draw("quantity").container.querySelector("span") as HTMLElement;
    expect(q.textContent).toBe("62.7 GiB");
    expect(q.title).toBe("65749368Ki");
    expect(draw("quantity-of").container.querySelector("span")?.title).toBe("1500m / 4");
  });

  it("bool: a decorative check or cross and the word", () => {
    const yes = draw("bool-true").container;
    expect(yes.querySelector("svg")?.getAttribute("data-icon")).toBe("check");
    expect(yes.querySelector("svg")?.getAttribute("aria-hidden")).toBe("true");
    expect(yes.textContent).toBe("Yes");
    const no = draw("bool-false").container;
    expect(no.querySelector("svg")?.getAttribute("data-icon")).toBe("x");
    expect(no.textContent).toBe("Disabled");
  });
});

describe("progress", () => {
  it("is a named progressbar with value and value text, and draws the percentage as text", () => {
    const {getByRole, container} = draw("progress");
    const bar = getByRole("progressbar", {name: "Progress"});
    expect(bar.getAttribute("aria-valuenow")).toBe("42");
    expect(bar.getAttribute("aria-valuemin")).toBe("0");
    expect(bar.getAttribute("aria-valuemax")).toBe("100");
    expect(bar.getAttribute("aria-valuetext")).toBe("42%");
    expect(container.textContent?.trim()).toBe("42%");
    expect(getByRole("progressbar").querySelector<HTMLElement>("span")?.style.width).toBe("42%");
  });

  it("uses the label as value text and computes a time range from the clock", () => {
    expect(draw("progress-label").getByRole("progressbar").getAttribute("aria-valuetext")).toBe("4 of 5 replicas");
    const range = draw("progress-range").getByRole("progressbar", {name: "Lifetime used"});
    expect(range.getAttribute("aria-valuenow")).toBe("50");
  });

  it("indeterminate has no value", () => {
    const bar = draw("progress-indeterminate").getByRole("progressbar");
    expect(bar.hasAttribute("aria-valuenow")).toBe(false);
    expect(bar.getAttribute("aria-valuetext")).toBe("Syncing");
  });
});

describe("meter", () => {
  it("is a meter with value, bounds and label", () => {
    const m = draw("meter").getByRole("meter", {name: "Replicas"});
    expect(m.getAttribute("aria-valuenow")).toBe("3");
    expect(m.getAttribute("aria-valuemin")).toBe("1");
    expect(m.getAttribute("aria-valuemax")).toBe("10");
    expect(m.getAttribute("aria-valuetext")).toBe("3 / 10");
  });

  it("takes the tone of the highest threshold reached and lists markers in its description", () => {
    expect(draw("meter-threshold").getByRole("meter").querySelector("span")?.className).toContain("bg-destructive");
    const m = draw("meter-markers").getByRole("meter", {description: "desired at 60%"});
    expect(m.querySelector<HTMLElement>("[data-marker=desired]")?.style.left).toBe("60%");
  });
});

describe("ref", () => {
  it("is a link named by its text and described by its kind, opened by the parent", () => {
    const onopen = vi.fn();
    const {getByRole} = draw("ref", {onopen});
    const link = getByRole("link", {name: "web", description: "Deployment"});
    tabbable(link);
    link.click();
    expect(onopen).toHaveBeenCalledWith(expect.objectContaining({name: "web", namespace: "prod"}), expect.any(MouseEvent));
    expect(draw("ref-kind", {onopen}).getByRole("link").textContent).toBe("Deployment web");
  });

  it("draws text for a kind the cluster does not serve, or without a parent to open it", () => {
    const {queryByRole, container} = draw("ref-unserved", {onopen: vi.fn()});
    expect(queryByRole("link")).toBeNull();
    expect(container.querySelector("span")?.title).toBe("Kind GitRepository is not served by this cluster");
    expect(draw("ref").queryByRole("link")).toBeNull();
  });
});

describe("link", () => {
  it("says where it leads, whatever its text and tooltip say", () => {
    const {getByRole} = render(Value, {value: {t: "link", text: "github.com/Vilsol/klados", tooltip: "https://github.com/Vilsol/klados", url: "https://evil.example/", safe: true}});
    expect(getByRole("link").title).toBe("https://github.com/Vilsol/klados\nhttps://evil.example/");
  });

  it("is an anchor that opens a new tab, or goes through the host when it can", () => {
    const plain = draw("link").getByRole("link", {name: "example.com/docs/runbook"});
    expect(plain.getAttribute("href")).toBe("https://example.com/docs/runbook");
    expect(plain.getAttribute("target")).toBe("_blank");
    expect(plain.getAttribute("rel")).toBe("noopener noreferrer");
    expect(plain.title).toBe("https://example.com/docs/runbook");
    const onexternal = vi.fn();
    const hosted = draw("link-text", {onexternal}).getByRole("link", {name: "Dashboard"});
    tabbable(hosted);
    const ev = new MouseEvent("click", {bubbles: true, cancelable: true});
    hosted.dispatchEvent(ev);
    expect(ev.defaultPrevented).toBe(true);
    expect(onexternal).toHaveBeenCalledWith("https://example.com/dashboards/42");
  });

  it("draws any other scheme as text", () => {
    const {queryByRole, container} = draw("link-unsafe");
    expect(queryByRole("link")).toBeNull();
    expect(container.textContent).toBe("javascript:alert(1)");
  });
});

describe("chips", () => {
  it("is a list of items with a '+N more' item", () => {
    const {getByRole, getAllByRole} = draw("chips-more");
    expect(getByRole("list")).toBeTruthy();
    expect(getAllByRole("listitem").map((li) => li.textContent)).toEqual(["a", "b", "+3 more"]);
  });

  it("square chips are named by their tooltips", () => {
    const items = draw("chips-square").getAllByRole("listitem");
    expect(items.map((li) => li.getAttribute("aria-label"))).toEqual(["init: completed", "app: CrashLoopBackOff"]);
    expect(items[1]?.className).toContain("bg-destructive");
  });

  it("a chip with a ref opens it", () => {
    const onopen = vi.fn();
    const link = draw("chips-ref", {onopen}).getByRole("link", {name: "web-0"});
    tabbable(link);
    link.click();
    expect(onopen).toHaveBeenCalledWith(expect.objectContaining({name: "web-0"}), expect.any(MouseEvent));
  });
});

describe("labels", () => {
  it("draws key=value items that filter the list and copy", () => {
    const onfilter = vi.fn();
    const oncopy = vi.fn();
    const {getByRole, getAllByRole} = draw("labels", {onfilter, oncopy});
    expect(getAllByRole("listitem")).toHaveLength(2);
    const filter = getByRole("button", {name: "app=web"});
    tabbable(filter);
    filter.click();
    expect(onfilter).toHaveBeenCalledWith("core.v1.pods", "app", "web");
    getByRole("button", {name: "Copy tier=frontend"}).click();
    expect(oncopy).toHaveBeenCalledWith("tier=frontend");
  });

  it("draws text without handlers or with filterLink off", () => {
    expect(draw("labels").queryByRole("button")).toBeNull();
    expect(draw("labels-more", {onfilter: vi.fn()}).queryByRole("button")).toBeNull();
    expect(draw("labels-more").container.textContent).toContain("+4 more");
  });
});

describe("icon and image", () => {
  it("an icon is an image named by its label", () => {
    const img = draw("icon").getByRole("img", {name: "Read-only"});
    expect(img.getAttribute("data-icon")).toBe("lock");
    expect(draw("icon-tone").container.querySelector("span")?.className).toContain("text-warning");
  });

  it("an unknown icon draws an honest placeholder, still named", () => {
    const img = draw("icon-unknown").getByRole("img", {name: "Mystery"});
    expect(img.getAttribute("data-icon-missing")).toBe("not-an-icon");
    expect(img.title).toContain("not-an-icon");
  });

  it("an image is the plugin's asset with alt text; anything else is not fetched", () => {
    const img = draw("image").getByRole("img", {name: "cert-manager"});
    expect(img.getAttribute("src")).toBe("/plugins/cert-manager/assets/logo.svg");
    expect(img.className).toContain("h-4");
    const remote = draw("image-remote");
    expect(remote.container.querySelector("img")).toBeNull();
    expect(remote.container.textContent).toBe("Tracker");
  });
});

describe("secret", () => {
  const b64 = (s: string) => btoa(s);

  const revealBtn = {name: "Reveal value of tls.crt"};

  it("is masked until revealed, for as long as the user wants", async () => {
    vi.useFakeTimers();
    const reveal = vi.fn(async () => b64("line 1\nline 2"));
    const {getByRole, container} = draw("secret", {reveal});
    expect(container.textContent).toContain("••••••");
    const btn = getByRole("button", revealBtn);
    tabbable(btn);
    await fireEvent.click(btn);
    await vi.waitFor(() => expect(container.textContent).toContain("line 1\nline 2"));
    expect(reveal).toHaveBeenCalledWith(expect.objectContaining({key: "tls.crt", name: "web-tls"}), false);
    await vi.advanceTimersByTimeAsync(3_600_000);
    expect(container.textContent).toContain("line 1");
    await fireEvent.click(getByRole("button", {name: "Hide value of tls.crt"}));
    expect(container.textContent).toContain("••••••");
    // Not kept: the next one is asked for again.
    await fireEvent.click(getByRole("button", revealBtn));
    expect(reveal).toHaveBeenCalledTimes(2);
  });

  it("is gone when nobody sees the panel, or the Secret changed", async () => {
    const reveal = async () => b64("hunter2");
    const props = {value: {...fx("secret").value, rev: "1"} as V, reveal};
    const {getByRole, container, rerender} = render(Value, props);
    for (const next of [{reveal: undefined}, {value: {...props.value, rev: "2"} as V}]) {
      await rerender(props);
      await fireEvent.click(getByRole("button", revealBtn));
      await vi.waitFor(() => expect(container.textContent).toContain("hunter2"));
      await rerender({...props, ...next});
      expect(container.textContent).not.toContain("hunter2");
      await rerender(props);
      expect(container.textContent).not.toContain("hunter2");
    }
  });

  it("does not show an answer that comes too late", async () => {
    const answers: ((b64: string) => void)[] = [];
    const reveal = () => new Promise<string>((done) => answers.push(done));
    const {getByRole, container, rerender} = render(Value, {value: fx("secret").value, reveal});
    await fireEvent.click(getByRole("button", revealBtn));
    await rerender({value: fx("secret").value, reveal: undefined});
    await rerender({value: fx("secret").value, reveal});
    answers[0]?.(b64("hunter2"));
    await tick();
    await tick();
    expect(container.textContent).not.toContain("hunter2");
  });

  it("copies text, or the base64 of a value that is not text, and shows nothing", async () => {
    const oncopy = vi.fn();
    const reveal = vi.fn(async () => b64("hunter2"));
    const text = draw("secret", {reveal, oncopy});
    await fireEvent.click(text.getByRole("button", {name: "Copy value of tls.crt"}));
    await vi.waitFor(() => expect(text.getByRole("button", {name: "Copied value of tls.crt"})).toBeTruthy());
    expect(oncopy).toHaveBeenCalledWith("hunter2");
    expect(reveal).toHaveBeenCalledWith(expect.anything(), true);
    expect(text.container.innerHTML).not.toContain("hunter2");
    const binary = btoa(String.fromCharCode(0xff, 0xfe, 0x00));
    const bin = draw("secret", {reveal: async () => binary, oncopy});
    await fireEvent.click(bin.getByRole("button", revealBtn));
    await vi.waitFor(() => expect(bin.container.textContent).toContain("ff fe 00"));
    expect(bin.container.textContent).toContain("Not text, 3 bytes");
    await fireEvent.click(bin.getByRole("button", {name: "Copy value of tls.crt"}));
    await vi.waitFor(() => expect(oncopy).toHaveBeenLastCalledWith(binary));
  });

  it("draws the beginning of a long value and copies all of it", async () => {
    const long = "0123456789abcdef".repeat(1 << 16);
    const oncopy = vi.fn();
    const {getByRole, container} = draw("secret", {reveal: async () => b64(long), oncopy});
    await fireEvent.click(getByRole("button", revealBtn));
    await vi.waitFor(() => expect(container.textContent).toContain("This is the beginning of 1,048,576 bytes"));
    expect(container.textContent?.length).toBeLessThan(70_000);
    await fireEvent.click(getByRole("button", {name: "Copy value of tls.crt"}));
    await vi.waitFor(() => expect(oncopy).toHaveBeenCalledWith(long));
    expect(secretStart({text: "a\n".repeat(5000), isText: true, bytes: 10_000}).text.split("\n")).toHaveLength(1000);
    expect(secretStart({text: "a\nb", isText: true, bytes: 3})).toEqual({text: "a\nb"});
  });

  it("says that an empty value is empty", async () => {
    const {getByRole, container} = draw("secret", {reveal: async () => ""});
    await fireEvent.click(getByRole("button", revealBtn));
    await vi.waitFor(() => expect(container.textContent).toContain("(empty)"));
  });

  it("shows a failed reveal as an error, and draws no controls without a reveal handler", async () => {
    const r = draw("secret", {reveal: async () => Promise.reject(new Error("forbidden"))});
    await fireEvent.click(r.getByRole("button", {name: "Reveal value of tls.crt"}));
    await vi.waitFor(() => expect(r.getByRole("img", {name: "Error", description: "forbidden"})).toBeTruthy());
    expect(draw("secret").queryByRole("button")).toBeNull();
  });
});

describe("sparkline", () => {
  it("is an image whose name summarises the series", () => {
    expect(draw("sparkline").getByRole("img", {name: "CPU, min 80m, max 240m, latest 120m"})).toBeTruthy();
    expect(draw("sparkline-usage").getByRole("img", {name: "Memory, min 1 GiB, max 1.5 GiB, latest 1.5 GiB"})).toBeTruthy();
  });

  it("a usage sparkline without points yet is pending", () => {
    expect(draw("sparkline-pending").getByRole("img", {name: "Loading"}).getAttribute("aria-busy")).toBe("true");
  });
});

describe("onClick on values that are controls of their own", () => {
  it("is not applied, so no control nests in another", () => {
    const onClick = {t: "action", k: "a", id: "x", label: "X", kind: "open", mutates: false} as const;
    const value = {...(fx("ref").value as V & {t: "ref"}), onClick};
    const {getAllByRole} = render(Value, {value, onaction: vi.fn(), onopen: vi.fn()});
    expect(getAllByRole("link")).toHaveLength(1);
  });
});

describe("onClick that is disabled", () => {
  it("stays a stop for the keyboard, says why and does nothing", async () => {
    const onaction = vi.fn();
    const value: V = {t: "text", text: "web-0", onClick: {t: "action", k: "a", id: "x", label: "X", kind: "open", mutates: false, disabled: true, disabledReason: "No such pod"}};
    const button = within(render(Value, {value, onaction}).container).getByRole("button", {name: "web-0", description: "No such pod"});
    expect(button.getAttribute("aria-disabled")).toBe("true");
    await fireEvent.click(button);
    expect(onaction).not.toHaveBeenCalled();
  });
});

describe("showKind", () => {
  it("does not repeat a kind the text already starts with", () => {
    const ref = {kind: "Issuer", name: "ca"};
    const text = (t: string) => render(Value, {value: {t: "ref", ref, text: t, showKind: true}}).container.textContent?.trim();
    expect(text("ca")).toBe("Issuer ca");
    expect(text("Issuer/ca")).toBe("Issuer/ca");
  });
});

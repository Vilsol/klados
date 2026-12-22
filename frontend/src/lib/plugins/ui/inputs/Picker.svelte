<script lang="ts">
  import {Popover} from "bits-ui";
  import {tick, untrack} from "svelte";
  import {Icon} from "../values";
  import type {PickItem, PickSource} from "./host";
  import {CONTROL, edge, ICON_BUTTON} from "./styles";

  // A button that shows the choice and opens a searchable list. Only the rows
  // on screen exist, so thousands of options cost no more than ten. The list
  // follows its source while it is open and keeps the highlighted row in place.
  let {
    id,
    fieldId,
    labelId,
    label,
    describedby,
    invalid,
    disabled,
    required = false,
    busy = false,
    multi = false,
    custom = false,
    selected,
    placeholder,
    source: openSource,
    onpick,
  }: {
    id: string;
    fieldId: string;
    labelId: string;
    label: string;
    describedby: string | undefined;
    invalid: boolean;
    disabled: boolean;
    required?: boolean;
    busy?: boolean;
    multi?: boolean;
    /** The search text itself may be chosen. */
    custom?: boolean;
    selected: PickItem[];
    placeholder?: string;
    source: () => PickSource;
    /** The new keys. */
    onpick: (keys: string[]) => void;
  } = $props();

  const LIST_HEIGHT = 288;
  const OVERSCAN = 4;

  let open = $state(false);
  let source = $state.raw<PickSource>();
  let query = $state("");
  let active = $state(0);
  let activeKey: string | undefined;
  let scrollTop = $state(0);
  let button: HTMLButtonElement | undefined = $state();
  let search: HTMLInputElement | undefined = $state();
  let list: HTMLDivElement | undefined = $state();

  const chosen = $derived(new Set(selected.map((s) => s.key)));
  const total = $derived(source?.total ?? 0);
  const typed = $derived(query.trim());
  // Checked against the rows at hand; a remote list matches by name anyway.
  const offersTyped = $derived(
    custom && typed !== "" && !Array.from({length: Math.min(total, 2000)}, (_, i) => source?.at(i)?.key).includes(typed),
  );
  const count = $derived(total + (offersTyped ? 1 : 0));
  const tall = $derived(Array.from({length: Math.min(total, 20)}, (_, i) => source?.at(i)).some((i) => i?.description || i?.gone));
  const height = $derived(tall ? 44 : 32);
  const first = $derived(Math.max(0, Math.floor(scrollTop / height) - OVERSCAN));
  const rows = $derived(Math.min(count - first, Math.ceil(LIST_HEIGHT / height) + 2 * OVERSCAN));
  const clearable = $derived(selected.length > 0 && !disabled && (multi || !required));
  const text = $derived(selected.map((s) => s.label).join(", "));

  const itemAt = (i: number): PickItem | undefined => (offersTyped && i === total ? {key: typed, label: `Use “${typed}”`} : source?.at(i));

  $effect(() => {
    source?.viewport?.(Math.floor(scrollTop / height), Math.ceil(LIST_HEIGHT / height));
  });

  // The options changed under an open menu: the highlight stays on its row and
  // the row stays where it is on screen.
  $effect.pre(() => {
    const n = count;
    if (!open || activeKey === undefined || itemAt(untrack(() => active))?.key === activeKey) {
      return;
    }
    untrack(() => {
      let to = -1;
      for (let i = 0; i < n && to < 0; i++) {
        to = itemAt(i)?.key === activeKey ? i : -1;
      }
      const from = active;
      active = to >= 0 ? to : Math.max(0, Math.min(active, n - 1));
      if (to >= 0 && list) {
        const top = list.scrollTop + (to - from) * height;
        tick().then(() => {
          if (list) {
            list.scrollTop = top;
          }
        });
      } else {
        activeKey = itemAt(active)?.key;
      }
    });
  });

  $effect(() => () => source?.close?.());

  async function show(text = "") {
    if (disabled || open) {
      return;
    }
    source = openSource();
    query = text;
    source.search(text);
    open = true;
    const at =
      multi || text !== ""
        ? -1
        : Array.from({length: Math.min(source.total, 2000)}, (_, i) => source?.at(i)?.key).indexOf(selected[0]?.key);
    active = Math.max(0, at);
    activeKey = itemAt(active)?.key;
    await tick();
    reveal(true);
  }

  function hide(focus = true) {
    if (!open) {
      return;
    }
    open = false;
    source?.close?.();
    source = undefined;
    activeKey = undefined;
    scrollTop = 0;
    if (focus) {
      button?.focus();
    }
  }

  function move(to: number) {
    active = Math.max(0, Math.min(count - 1, to));
    activeKey = itemAt(active)?.key;
    reveal();
  }

  function reveal(center = false) {
    if (!list) {
      return;
    }
    const top = active * height;
    if (center) {
      list.scrollTop = Math.max(0, top - LIST_HEIGHT / 2);
    } else if (top < list.scrollTop) {
      list.scrollTop = top;
    } else if (top + height > list.scrollTop + list.clientHeight) {
      list.scrollTop = top + height - list.clientHeight;
    }
    scrollTop = list.scrollTop;
  }

  function pick(i: number) {
    const item = itemAt(i);
    if (!item || disabled) {
      return;
    }
    if (!multi) {
      onpick([item.key]);
      hide();
      return;
    }
    const keys = selected.map((s) => s.key);
    onpick(keys.includes(item.key) ? keys.filter((k) => k !== item.key) : [...keys, item.key]);
  }

  function onbuttonkey(e: KeyboardEvent) {
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      show();
    } else if ((e.key === "Delete" || e.key === "Backspace") && clearable) {
      e.preventDefault();
      onpick([]);
    } else if (e.key.length === 1 && e.key !== " " && !e.ctrlKey && !e.metaKey && !e.altKey && !e.isComposing) {
      e.preventDefault();
      show(e.key);
    }
  }

  function onsearchkey(e: KeyboardEvent) {
    if (e.isComposing) {
      return;
    }
    const page = Math.floor(LIST_HEIGHT / height) - 1;
    const to: Record<string, () => number> = {
      ArrowDown: () => (active + 1) % count,
      ArrowUp: () => (active - 1 + count) % count,
      PageDown: () => active + page,
      PageUp: () => active - page,
    };
    if (query === "") {
      to.Home = () => 0;
      to.End = () => count - 1;
    }
    if (e.key === "Enter") {
      e.preventDefault();
      pick(active);
    } else if (e.key === "Tab") {
      // The menu closes and the focus goes on from the button, as from a select.
      e.stopPropagation();
      hide();
    } else if (Object.hasOwn(to, e.key) && count > 0) {
      e.preventDefault();
      move(to[e.key]?.() ?? 0);
    }
  }
</script>

<div class="relative w-full">
  <button
    bind:this={button}
    {id}
    type="button"
    role="combobox"
    aria-haspopup="dialog"
    aria-expanded={open}
    aria-controls={open ? `${id}-list` : undefined}
    aria-labelledby={labelId}
    aria-describedby={describedby}
    aria-invalid={invalid || undefined}
    aria-required={required || undefined}
    aria-disabled={disabled || undefined}
    aria-busy={busy || undefined}
    class="{CONTROL} {edge(invalid)} w-full text-start flex items-center cursor-pointer {clearable ? 'pe-14' : 'pe-8'}"
    title={text.length > 40 ? text : undefined}
    onclick={() => (open ? hide() : show())}
    onkeydown={onbuttonkey}
  >
    <span class="flex-1 truncate {text ? '' : 'text-muted'}"
      >{selected.length > 3 ? `${selected.length} selected: ` : ""}{text || placeholder || "Choose…"}</span
    >
  </button>
  {#if clearable}
    <button
      type="button"
      tabindex="-1"
      class="{ICON_BUTTON} absolute end-7 top-1/2 -translate-y-1/2"
      aria-label="Clear {label}"
      title="Clear (Delete)"
      onclick={() => {
        onpick([]);
        button?.focus();
      }}
    >
      <Icon name="x" />
    </button>
  {/if}
  <span class="absolute end-2.5 top-1/2 -translate-y-1/2 text-muted pointer-events-none flex">
    <Icon name={busy ? "loader" : "chevron-down"} class={busy ? "motion-safe:animate-spin" : ""} />
  </span>
</div>

<Popover.Root
  bind:open={() => open,
    (o) => {
      if (!o) {
        hide(false);
      }
    }}
>
  <Popover.Portal>
    <Popover.Content
      customAnchor={button ?? null}
      align="start"
      sideOffset={4}
      class="z-[60] rounded border border-border bg-bg text-fg shadow-lg flex flex-col w-[var(--bits-popover-anchor-width)] min-w-56 outline-none"
      aria-label="Choose {label}"
      data-field={fieldId}
      role="dialog"
      trapFocus={false}
      onOpenAutoFocus={(e) => {
        e.preventDefault();
        search?.focus();
      }}
      onCloseAutoFocus={(e) => e.preventDefault()}
      onEscapeKeydown={() => button?.focus()}
      onInteractOutside={(e) => {
        if (button?.contains(e.target as Node)) {
          e.preventDefault();
        }
      }}
    >
      <div class="flex items-center gap-2 px-2 border-b border-border">
        <Icon name="search" class="text-muted" />
        <input
          bind:this={search}
          type="text"
          role="combobox"
          aria-label="Search {label}"
          aria-expanded="true"
          aria-autocomplete="list"
          aria-controls="{id}-list"
          aria-activedescendant={count > 0 ? `${id}-o${active}` : undefined}
          class="flex-1 min-w-0 bg-transparent py-1.5 text-sm outline-none placeholder:text-muted"
          placeholder={custom ? "Search or type a value…" : "Search…"}
          autocomplete="off"
          spellcheck="false"
          value={query}
          oninput={(e) => {
            query = e.currentTarget.value;
            source?.search(query);
            active = 0;
            activeKey = undefined;
            scrollTop = 0;
            if (list) {
              list.scrollTop = 0;
            }
            tick().then(() => {
              activeKey = itemAt(0)?.key;
            });
          }}
          onkeydown={onsearchkey}
        >
      </div>
      <div
        bind:this={list}
        id="{id}-list"
        role="listbox"
        aria-label={label}
        aria-multiselectable={multi || undefined}
        aria-busy={busy || undefined}
        tabindex="-1"
        class="overflow-y-auto overscroll-contain relative outline-none"
        style="max-height: min({LIST_HEIGHT}px, calc(var(--bits-popover-content-available-height) - 3rem))"
        onscroll={(e) => (scrollTop = e.currentTarget.scrollTop)}
      >
        <div role="presentation" style="height: {count * height}px">
          {#each {length: Math.max(0, rows)} as _, n (first + n)}
            {@const i = first + n}
            {@const item = itemAt(i)}
            <div
              id="{id}-o{i}"
              role="option"
              tabindex="-1"
              aria-selected={!!item && chosen.has(item.key)}
              aria-setsize={count}
              aria-posinset={i + 1}
              aria-busy={!item || undefined}
              class="absolute inset-x-0 px-2.5 flex items-center gap-2 text-sm cursor-pointer {i === active ? 'bg-surface-hover' : ''}"
              style="height: {height}px; top: {i * height}px"
              onpointermove={() => {
                if (active !== i) {
                  active = i;
                  activeKey = item?.key;
                }
              }}
              onpointerdown={(e) => e.preventDefault()}
              onclick={() => pick(i)}
              onkeydown={(e) => {
                if (e.key === "Enter") {
                  pick(i);
                }
              }}
            >
              {#if item}
                {#if multi}
                  <span
                    class="shrink-0 w-3.5 h-3.5 rounded border flex items-center justify-center {chosen.has(item.key) ? 'bg-accent border-accent text-accent-fg' : 'border-muted'}"
                    >{#if chosen.has(item.key)}
                      <Icon name="check" size="xs" />
                    {/if}</span
                  >
                {/if}
                <span class="flex-1 min-w-0">
                  <span class="block truncate" title={item.label}>{item.label}</span>
                  {#if item.description || item.gone}
                    <span class="block truncate text-xs {i === active ? 'text-fg' : 'text-muted'}" title={item.description}
                      >{item.gone ? "No longer available" : item.description}</span
                    >
                  {/if}
                </span>
                {#if !multi && chosen.has(item.key)}
                  <Icon name="check" class="text-accent" />
                {/if}
              {:else}
                <span class="h-3 w-2/3 rounded bg-surface-hover motion-safe:animate-pulse"></span>
              {/if}
            </div>
          {/each}
        </div>
      </div>
      <p class={count > 0 ? "sr-only" : "px-3 py-2 text-sm text-muted"} role="status">
        {#if count > 0}
          {count.toLocaleString("en-US")} {count === 1 ? "choice" : "choices"}
        {:else}
          {source?.status ?? ""}
        {/if}
      </p>
    </Popover.Content>
  </Popover.Portal>
</Popover.Root>

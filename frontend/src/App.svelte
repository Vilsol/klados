<script lang="ts">
  import Router from "svelte-spa-router";
  import {routes} from "./routes/routes";
  import Layout from "$lib/components/Layout.svelte";
  import {Notification, confirmDiscardEdits} from "@klados/ui";
  import CommandPalette from "$lib/components/CommandPalette.svelte";
  import {onMount} from "svelte";
  import {clusterStore} from "$lib/stores/cluster.svelte";
  import {sessionStore} from "$lib/stores/session.svelte";
  import {setTheme} from "$lib/theme.svelte";
  import {descriptorRegistry} from "$lib/registry/index";
  import "$lib/navTiming";
  import {shortcutStore} from "$lib/stores/shortcuts.svelte";
  import {Events} from "@wailsio/runtime";
  import {LogFrontend, GetSession, SaveUIState} from "$api/github.com/Vilsol/klados/internal/services/appservice.js";
  import type {TabState} from "$api/github.com/Vilsol/klados/internal/session/models.js";
  import PanelWindow from "$lib/components/PanelWindow.svelte";
  import ContextGate from "$lib/components/ContextGate.svelte";
  import StackTrace from "stacktrace-js";
  import {createResourceStore} from "$lib/stores/createResource.svelte";
  import GlobalDialogs from "$lib/components/GlobalDialogs.svelte";
  import {applyManifestStore} from "$lib/stores/applyManifest.svelte";
  import {preferencesStore} from "$lib/stores/preferences.svelte";
  import ShortcutHelpDialog from "$lib/components/ShortcutHelpDialog.svelte";
  import {fireShortcutAction} from "$lib/stores/shortcutActions";
  import {push} from "svelte-spa-router";
  import {paths, parseDetailPath} from "$lib/paths";
  import VolumeBrowserDialog from "$lib/components/VolumeBrowserDialog.svelte";
  import VolumeBrowserCollisionDialog from "$lib/components/VolumeBrowserCollisionDialog.svelte";
  import OrphanCleanupToast from "$lib/components/OrphanCleanupToast.svelte";
  import PluginOperations from "$lib/components/PluginOperations.svelte";
  import {volumeBrowserStore} from "$lib/stores/volumeBrowser.svelte";
  import {notificationStore} from "$lib/stores/notification.svelte";
  import {focusedPVC} from "$lib/utils/focusedPVC";
  import {installReloadGuard} from "$lib/utils/reloadGuard";
  import {notifyDrainEnds} from "$lib/utils/drainToasts";
  import {capabilitiesStore} from "$lib/stores/capabilities.svelte";

  const panelId = new URLSearchParams(window.location.search).get("panel");
  let paletteOpen = $state(false);
  let shortcutsHelpOpen = $state(false);

  function logToBackend(level: string, message: string, detail: string) {
    LogFrontend(level, message, detail).catch(() => {
      /* empty */
    });
  }

  async function logError(msg: string, err: Error | undefined) {
    let stack = "";
    if (err) {
      try {
        const frames = await StackTrace.fromError(err);
        stack = frames
          .map((f) => `  at ${f.getFunctionName() ?? "<anonymous>"} (${f.getFileName()}:${f.getLineNumber()}:${f.getColumnNumber()})`)
          .join("\n");
      } catch {
        stack = err.stack ?? "";
      }
    }
    logToBackend("error", msg, stack);
  }

  function argsToLog(args: unknown[]): [string, Error | undefined] {
    const err = args.find((a) => a instanceof Error) as Error | undefined;
    const msg = args.map((a) => (a instanceof Error ? a.message : String(a))).join(" ");
    return [msg, err];
  }

  onMount(() => {
    // biome-ignore lint/suspicious/noConsole: intentional console override
    const origDebug = console.debug.bind(console);
    // biome-ignore lint/suspicious/noConsole: intentional console override
    const origError = console.error.bind(console);
    // biome-ignore lint/suspicious/noConsole: intentional console override
    const origWarn = console.warn.bind(console);
    console.debug = (...args) => {
      const [m] = argsToLog(args);
      logToBackend("debug", m, "");
    };
    console.error = (...args) => {
      origError(...args);
      const [m, e] = argsToLog(args);
      logError(m, e);
    };
    console.warn = (...args) => {
      origWarn(...args);
      const [m, e] = argsToLog(args);
      logToBackend("warn", m, e?.stack ?? "");
    };
    window.onerror = (_msg, _src, _line, _col, err) => {
      logError(String(_msg), err);
    };
    window.onunhandledrejection = (e) => {
      const err = e.reason instanceof Error ? e.reason : undefined;
      const msg = err ? err.message : String(e.reason);
      logError(`Unhandled rejection: ${msg}`, err);
    };

    let unsubPlugins: (() => void) | undefined;
    let handler: ((e: KeyboardEvent) => void) | undefined;
    const removeReloadGuard = installReloadGuard(() => capabilitiesStore.mode === "desktop");
    const removeDrainToasts = panelId ? undefined : notifyDrainEnds();

    (async () => {
      // A pop-out shows one panel: it never restores or records the main
      // window's session (tabs, the viewed and last active cluster).
      if (panelId) {
        clusterStore.enterPopout();
      }
      try {
        const sess = panelId ? null : await GetSession();
        if (sess) {
          const tabs = (sess.openTabs ?? []).map((t: TabState) => ({
            clusterContext: t.clusterContext ?? "",
            gvr: t.gvr ?? "",
            namespace: t.namespace ?? "",
            name: t.name ?? "",
            scrollPosition: t.scrollPosition ?? 0,
          }));
          sessionStore.restore(tabs, sess.activeTab ?? 0, sess.sidebarCollapsed ?? false, sess.terminalFontSize || undefined, sess.sidebarWidth || undefined);
        }
      } catch {
        // Session restore not available
      }

      await clusterStore.loadContexts();
      // Tabs stored before context ids, or under a held name, carry a name.
      sessionStore.migrateTabContexts((ref) => clusterStore.migrateRef(ref));
      preferencesStore.subscribe();
      await preferencesStore.load(clusterStore.activeContext ?? "");
      await descriptorRegistry.load();

      unsubPlugins = Events.On("plugins:loaded", () => {
        descriptorRegistry.reloadPlugins();
      });

      shortcutStore.register({
        id: "command-palette",
        keys: "Control+k",
        description: "Open command palette",
        modes: ["normal", "editor"],
        category: "General",
        action: () => {
          paletteOpen = true;
        },
      });

      shortcutStore.register({
        id: "shortcut-help",
        keys: "?",
        description: "Show keyboard shortcuts",
        category: "General",
        action: () => {
          shortcutsHelpOpen = true;
        },
      });

      shortcutStore.register({
        id: "focus-search",
        keys: "/",
        description: "Focus search / filter bar",
        category: "General",
        action: () => {
          fireShortcutAction("focusSearch");
        },
      });

      shortcutStore.register({
        id: "focus-search-ctrl",
        keys: "Control+f",
        description: "Focus search / filter bar",
        category: "General",
        hidden: true,
        action: () => {
          fireShortcutAction("focusSearch");
        },
      });

      shortcutStore.register({
        id: "escape",
        keys: "Escape",
        description: "Close dialog / go back",
        modes: ["normal", "editor"],
        category: "General",
        action: () => {
          if (shortcutsHelpOpen) {
            shortcutsHelpOpen = false;
          } else if (paletteOpen) {
            paletteOpen = false;
          } else if (createResourceStore.open) {
            createResourceStore.close();
          } else if (applyManifestStore.open) {
            applyManifestStore.close();
          } else {
            // On detail page — navigate back to resource list
            const detail = parseDetailPath(location.hash.slice(1));
            if (detail && confirmDiscardEdits(document.getElementById("main-content"))) {
              push(paths.list(detail.ctx, detail.gvr));
            }
          }
        },
      });

      shortcutStore.register({
        id: "confirm-dialog",
        keys: "Control+Enter",
        description: "Confirm / submit dialog",
        modes: ["normal", "editor"],
        category: "General",
        action: () => {
          fireShortcutAction("confirmDialog");
        },
      });

      shortcutStore.register({
        id: "toggle-sidebar",
        keys: "Control+b",
        description: "Toggle sidebar",
        category: "Navigation",
        action: () => {
          sessionStore.toggleSidebar();
        },
      });

      shortcutStore.register({
        id: "create-resource",
        keys: "Control+Shift+N",
        description: "Create new resource",
        category: "Resources",
        action: () => {
          const context = clusterStore.activeContext;
          if (!context) {
            notificationStore.push("Open a cluster to create a resource in", "info");
            return;
          }
          createResourceStore.openDialog({context});
        },
      });

      shortcutStore.register({
        id: "apply-manifest",
        keys: "Control+Shift+A",
        description: "Apply manifest",
        category: "Resources",
        action: () => {
          const context = clusterStore.activeContext;
          if (!context) {
            notificationStore.push("Open a cluster to apply a manifest to", "info");
            return;
          }
          applyManifestStore.openDialog({context});
        },
      });

      shortcutStore.register({
        id: "browse-volume",
        keys: "",
        description: "Browse volume of selected PVC",
        category: "Resources",
        action: () => {
          if (!clusterStore.canMutate()) {
            return;
          }
          const pvc = focusedPVC();
          if (!pvc) {
            notificationStore.push("Select a PVC to browse its volume", "info");
            return;
          }
          void volumeBrowserStore.spawn(pvc.contextName, pvc.namespace, pvc.name);
        },
      });

      handler = (e: KeyboardEvent) => shortcutStore.dispatch(e);
      window.addEventListener("keydown", handler);

      // WebKitGTK doesn't wire Ctrl+Z/Y to undo/redo for native inputs
      window.addEventListener("keydown", (e: KeyboardEvent) => {
        const el = document.activeElement;
        if (!(el instanceof HTMLInputElement || el instanceof HTMLTextAreaElement)) {
          return;
        }
        if (e.ctrlKey && !e.altKey && !e.metaKey) {
          if (e.key === "z" && !e.shiftKey) {
            e.preventDefault();
            document.execCommand("undo");
          } else if ((e.key === "z" && e.shiftKey) || e.key === "y") {
            e.preventDefault();
            document.execCommand("redo");
          }
        }
      });
    })();

    return () => {
      if (handler) {
        window.removeEventListener("keydown", handler);
      }
      unsubPlugins?.();
      removeReloadGuard();
      removeDrainToasts?.();
      preferencesStore.destroy();
    };
  });

  // Reload preferences when active cluster changes
  $effect(() => {
    const ctx = clusterStore.activeContext;
    preferencesStore.load(ctx ?? "");
  });

  $effect(() => {
    const theme = preferencesStore.prefs.theme;
    if (theme) {
      setTheme(theme as "light" | "dark" | "system");
    }
  });

  $effect(() => {
    const color = preferencesStore.prefs.accentColor;
    if (color) {
      document.documentElement.style.setProperty("--color-accent", color);
    } else {
      document.documentElement.style.removeProperty("--color-accent");
    }
  });

  $effect(() => {
    const colors = preferencesStore.prefs.containerStateColors;
    for (const state of ["creating", "starting", "healthy"] as const) {
      const color = colors?.[state];
      if (color) {
        document.documentElement.style.setProperty(`--color-state-${state}`, color);
      } else {
        document.documentElement.style.removeProperty(`--color-state-${state}`);
      }
    }
  });

  $effect(() => {
    const size = preferencesStore.prefs.fontSize;
    if (size > 0) {
      document.documentElement.style.setProperty("font-size", `${size}px`);
    } else {
      document.documentElement.style.removeProperty("font-size");
    }
  });

  // Persist UI state whenever tabs/sidebar/fontSize change.
  // Debounced so high-frequency changes (sidebar resize drag) don't flood Wails IPC.
  let saveUITimer: ReturnType<typeof setTimeout> | null = null;
  $effect(() => {
    if (panelId) {
      return;
    }
    const tabs = sessionStore.tabs;
    const activeTab = sessionStore.activeTabIndex;
    const sidebarCollapsed = sessionStore.sidebarCollapsed;
    const terminalFontSize = sessionStore.terminalFontSize;
    const sidebarWidth = sessionStore.sidebarWidth;
    if (saveUITimer !== null) {
      clearTimeout(saveUITimer);
    }
    saveUITimer = setTimeout(() => {
      saveUITimer = null;
      SaveUIState(
        tabs.map((t) => ({
          clusterContext: t.clusterContext,
          gvr: t.gvr,
          namespace: t.namespace,
          name: t.name,
          scrollPosition: t.scrollPosition ?? 0,
        })),
        activeTab,
        sidebarCollapsed,
        terminalFontSize,
        sidebarWidth,
      ).catch(() => {
        /* empty */
      });
    }, 150);
  });
</script>

{#if panelId}
  <PanelWindow {panelId} />
{:else}
  <Layout>
    <ContextGate><Router {routes} /></ContextGate>
  </Layout>
  <CommandPalette bind:open={paletteOpen} />
  <GlobalDialogs />
  <ShortcutHelpDialog bind:open={shortcutsHelpOpen} />
  {#if volumeBrowserStore.dialog}
    {@const d = volumeBrowserStore.dialog}
    <VolumeBrowserDialog
      open={true}
      context={d.context}
      namespace={d.namespace}
      pvcName={d.pvcName}
      initial={d.initial}
      onsubmit={(overrides) => d.resolve(overrides)}
      oncancel={() => d.resolve(null)}
    />
  {/if}
  {#if volumeBrowserStore.collision}
    {@const c = volumeBrowserStore.collision}
    <VolumeBrowserCollisionDialog
      open={true}
      existingPodName={c.existingPodName}
      pvcName={c.pvcName}
      onattach={() => c.resolve('attach')}
      onreplace={() => c.resolve('replace')}
      oncancel={() => c.resolve('cancel')}
    />
  {/if}
  <OrphanCleanupToast />
{/if}
<Notification>
  {#if !panelId}
    <PluginOperations />
  {/if}
</Notification>

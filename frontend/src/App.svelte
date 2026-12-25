<script lang="ts">
  import Router from "svelte-spa-router";
  import {routes} from "./routes/routes";
  import Layout from "$lib/components/Layout.svelte";
  import {Notification} from "@klados/ui";
  import CommandPalette from "$lib/components/CommandPalette.svelte";
  import {onMount, tick} from "svelte";
  import {clusterStore} from "$lib/stores/cluster.svelte";
  import {sessionStore} from "$lib/stores/session.svelte";
  import {setTheme} from "$lib/theme.svelte";
  import {descriptorRegistry} from "$lib/registry/index";
  import "$lib/navTiming";
  import {shortcutStore} from "$lib/stores/shortcuts.svelte";
  import {GetSession, SaveUIState} from "$api/github.com/Vilsol/klados/internal/services/appservice.js";
  import PanelWindow from "$lib/components/PanelWindow.svelte";
  import {Events} from "@wailsio/runtime";
  import {failedAt, uncaught} from "$lib/caught";
  import ContextGate from "$lib/components/ContextGate.svelte";
  import Part from "$lib/components/Part.svelte";
  import {createResourceStore} from "$lib/stores/createResource.svelte";
  import GlobalDialogs from "$lib/components/GlobalDialogs.svelte";
  import {applyManifestStore} from "$lib/stores/applyManifest.svelte";
  import {preferencesStore} from "$lib/stores/preferences.svelte";
  import ShortcutHelpDialog from "$lib/components/ShortcutHelpDialog.svelte";
  import {fireShortcutAction} from "$lib/stores/shortcutActions";
  import {push, router} from "svelte-spa-router";
  import {paths, parseDetailPath} from "$lib/paths";
  import VolumeBrowserDialog from "$lib/components/VolumeBrowserDialog.svelte";
  import VolumeBrowserCollisionDialog from "$lib/components/VolumeBrowserCollisionDialog.svelte";
  import OrphanCleanupToast from "$lib/components/OrphanCleanupToast.svelte";
  import PluginOperations from "$lib/components/PluginOperations.svelte";
  import {volumeBrowserStore} from "$lib/stores/volumeBrowser.svelte";
  import {notificationStore} from "$lib/stores/notification.svelte";
  import {focusedPVC} from "$lib/utils/focusedPVC";
  import {installReloadGuard} from "$lib/utils/reloadGuard";
  import {capabilitiesStore} from "$lib/stores/capabilities.svelte";

  const panelId = new URLSearchParams(window.location.search).get("panel");
  let paletteOpen = $state(false);
  let shortcutsHelpOpen = $state(false);
  // Nothing is saved over a session that could not be read.
  let sessionRead = $state(false);

  onMount(() => {
    const removeReloadGuard = installReloadGuard(() => capabilitiesStore.mode === "desktop");
    // Of klados itself, where no request or page can say it.
    const unsubFailed = panelId ? undefined : Events.On("app:failed", ({data}: {data?: string}) => data && failedAt(data));

    // The keys work before anything is loaded. A list has its search only then: whoever
    // asked for it meanwhile gets it.
    let loading = true;
    let searchAsked = false;
    const focusSearch = () => {
      searchAsked = loading;
      fireShortcutAction("focusSearch");
    };
    shortcutStore.register({
      id: "command-palette",
      keys: "Control+k",
      description: "Open command palette",
      modes: ["normal", "editor"],
      category: "General",
      action: () => {
        paletteOpen = !paletteOpen;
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
        focusSearch();
      },
    });

    shortcutStore.register({
      id: "focus-search-ctrl",
      keys: "Control+f",
      description: "Focus search / filter bar",
      category: "General",
      hidden: true,
      action: () => {
        focusSearch();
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
          if (detail) {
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

    const handler = (e: KeyboardEvent) => shortcutStore.dispatch(e);
    window.addEventListener("keydown", handler);

    (async () => {
      // A pop-out shows one panel: it never restores or records the main
      // window's session (tabs, the viewed and last active cluster).
      if (panelId) {
        clusterStore.enterPopout();
      }
      try {
        const sess = panelId ? null : await GetSession();
        sessionRead = true;
        if (sess) {
          // Collapsed by now is what the user did since the page is there.
          const collapsed = (sess.sidebarCollapsed ?? false) !== sessionStore.sidebarCollapsed;
          sessionStore.restore(collapsed, sess.terminalFontSize || undefined, sess.sidebarWidth || undefined);
        }
      } catch {
        // Session restore not available
      }

      // The list of the clusters has its own Retry, for which the rest must be there.
      await clusterStore.loadContexts().catch(uncaught);
      preferencesStore.subscribe();
      await preferencesStore.load(clusterStore.activeContext ?? "");
      await descriptorRegistry.load();
      loading = false;
      if (searchAsked) {
        await tick();
        fireShortcutAction("focusSearch");
      }
    })();

    return () => {
      window.removeEventListener("keydown", handler);
      removeReloadGuard();
      unsubFailed?.();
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

  // Persist UI state whenever sidebar/fontSize change.
  // Debounced so high-frequency changes (sidebar resize drag) don't flood Wails IPC.
  let saveUITimer: ReturnType<typeof setTimeout> | null = null;
  $effect(() => {
    if (panelId || !sessionRead) {
      return;
    }
    const sidebarCollapsed = sessionStore.sidebarCollapsed;
    const terminalFontSize = sessionStore.terminalFontSize;
    const sidebarWidth = sessionStore.sidebarWidth;
    if (saveUITimer !== null) {
      clearTimeout(saveUITimer);
    }
    saveUITimer = setTimeout(() => {
      saveUITimer = null;
      SaveUIState(sidebarCollapsed, terminalFontSize, sidebarWidth).catch(() => {
        /* empty */
      });
    }, 150);
  });
</script>

{#if panelId}
  <PanelWindow {panelId} />
{:else}
  <Layout>
    <Part name="this page" of={router.location}><ContextGate><Router {routes} /></ContextGate></Part>
  </Layout>
  <Part name="the command palette" of={paletteOpen} onclose={() => (paletteOpen = false)}><CommandPalette bind:open={paletteOpen} /></Part>
  <GlobalDialogs />
  <Part name="the shortcuts" of={shortcutsHelpOpen} onclose={() => (shortcutsHelpOpen = false)}><ShortcutHelpDialog bind:open={shortcutsHelpOpen} /></Part>
  {#if volumeBrowserStore.dialog}
    {@const d = volumeBrowserStore.dialog}
    <Part name="this dialog" onclose={() => d.resolve(null)}>
      <VolumeBrowserDialog
        open={true}
        context={d.context}
        namespace={d.namespace}
        pvcName={d.pvcName}
        initial={d.initial}
        onsubmit={(overrides) => d.resolve(overrides)}
        oncancel={() => d.resolve(null)}
      />
    </Part>
  {/if}
  {#if volumeBrowserStore.collision}
    {@const c = volumeBrowserStore.collision}
    <Part name="this dialog" onclose={() => c.resolve('cancel')}>
      <VolumeBrowserCollisionDialog
        open={true}
        existingPodName={c.existingPodName}
        pvcName={c.pvcName}
        onattach={() => c.resolve('attach')}
        onreplace={() => c.resolve('replace')}
        oncancel={() => c.resolve('cancel')}
      />
    </Part>
  {/if}
  <Part name="the volumes that were left" line class="fixed bottom-4 left-4 z-50 border"><OrphanCleanupToast /></Part>
{/if}
<Notification>
  {#if !panelId}
    <Part name="what plugins do" line class="pointer-events-auto border"><PluginOperations /></Part>
  {/if}
</Notification>

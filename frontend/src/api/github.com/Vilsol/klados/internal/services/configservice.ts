// Web-transport facade for klados.v1.ConfigService.

import { configSvc, fromJsonBytes, toJsonBytes } from "$lib/transport/clients";
import type { ClusterSettingsPatch, ContainerStateColors, GVRColumnPrefs, LoadingConfig, SavedFilter, VolumeBrowserConfig } from "../config/models";

export function SetTheme(theme: string) {
    return configSvc.setTheme({ theme }).then(() => undefined);
}

export function SetTerminalWebGL(enabled: boolean) {
    return configSvc.setTerminalWebGL({ enabled }).then(() => undefined);
}

export function GetCompactRows() {
    return configSvc.getCompactRows({}).then((r) => r.value);
}

export function SetCompactRows(compact: boolean) {
    return configSvc.setCompactRows({ enabled: compact }).then(() => undefined);
}

// Replaces realtime.loading; a field left out takes the default.
export function SetRealtimeLoading(loading: LoadingConfig) {
    return configSvc.setRealtimeLoading({ loadingJson: toJsonBytes(loading) }).then(() => undefined);
}

export function GetConfig() {
    return configSvc.getConfig({}).then((r) => fromJsonBytes(r.resultJson));
}

export function GetResolvedPrefs(ctxName: string) {
    return configSvc.getResolvedPrefs({ context: ctxName }).then((r) => fromJsonBytes(r.resultJson));
}

export function GetColumnPrefs(gvr: string) {
    return configSvc.getColumnPrefs({ gvr }).then((r) => fromJsonBytes(r.resultJson));
}

export function SetColumnPrefs(gvr: string, prefs: GVRColumnPrefs | null) {
    return configSvc.setColumnPrefs({ gvr, prefsJson: toJsonBytes(prefs) }).then(() => undefined);
}

export function DeleteColumnPrefs(gvr: string) {
    return configSvc.deleteColumnPrefs({ gvr }).then(() => undefined);
}

export function SetAccentColor(color: string) {
    return configSvc.setAccentColor({ value: color }).then(() => undefined);
}

export function SetFontSize(size: number) {
    return configSvc.setFontSize({ size }).then(() => undefined);
}

export function SetStartupBehavior(behavior: string, cluster: string) {
    return configSvc.setStartupBehavior({ behavior, cluster }).then(() => undefined);
}

export function SetKeybinding(actionID: string, keys: string) {
    return configSvc.setKeybinding({ actionId: actionID, keys }).then(() => undefined);
}

export function ResetKeybindings() {
    return configSvc.resetKeybindings({}).then(() => undefined);
}

export function GetClusterPrefs(ctxName: string) {
    return configSvc.getClusterPrefs({ context: ctxName }).then((r) => fromJsonBytes(r.resultJson));
}

// Applies patch to ctxName's cluster prefs on the server, under the config
// lock, so fields other clients write (saved filters, column preferences) are
// never overwritten. An absent key is left alone; null, "" or [] clears the
// field (the cluster inherits).
export function UpdateClusterSettings(ctxName: string, patch: ClusterSettingsPatch) {
    return configSvc.updateClusterSettings({ context: ctxName, patchJson: toJsonBytes(patch) }).then(() => undefined);
}

export function GetSavedFilters(gvr: string) {
    return configSvc.getSavedFilters({ gvr }).then((r) => fromJsonBytes(r.resultJson) ?? []);
}

export function SetSavedFilters(gvr: string, filters: SavedFilter[] | null) {
    return configSvc.setSavedFilters({ gvr, filtersJson: toJsonBytes(filters ?? []) }).then(() => undefined);
}

export function SetClusterSavedFilters(ctxName: string, gvr: string, filters: SavedFilter[] | null) {
    return configSvc
        .setClusterSavedFilters({ context: ctxName, gvr, filtersJson: toJsonBytes(filters ?? []) })
        .then(() => undefined);
}

export function SetContainerStateColors(colors: ContainerStateColors | null) {
    return configSvc.setContainerStateColors({ colorsJson: toJsonBytes(colors) }).then(() => undefined);
}

export function SetVolumeBrowser(vb: VolumeBrowserConfig | null) {
    return configSvc.setVolumeBrowser({ configJson: toJsonBytes(vb) }).then(() => undefined);
}

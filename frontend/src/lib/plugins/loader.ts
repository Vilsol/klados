import {Events} from "@wailsio/runtime";
import type {Component} from "svelte";
import {notificationStore} from "$lib/stores/notification.svelte.js";
import {serverMessage} from "$lib/utils/errors";

// null: it failed to load, and is not tried again until its plugin is loaded anew.
const moduleCache = new Map<string, Component | null>();
// A browser loads each URL once, so what a plugin is loaded anew with has other URLs.
const versions = new Map<string, number>();

export async function loadPluginComponent(pluginName: string, componentPath: string, baseURL: string): Promise<Component | null> {
  const version = versions.get(pluginName);
  const url = `${baseURL}/${pluginName}/${componentPath}${version ? `?v=${version}` : ""}`;
  const cached = moduleCache.get(url);
  if (cached !== undefined) {
    return cached;
  }
  try {
    const mod = await import(/* @vite-ignore */ url);
    const component = mod.default as Component;
    moduleCache.set(url, component);
    return component;
  } catch (err) {
    if (moduleCache.get(url) === undefined) {
      moduleCache.set(url, null);
      notificationStore.error(`Plugin "${pluginName}" component failed to load`, serverMessage(err));
    }
    return null;
  }
}

if (typeof window !== "undefined") {
  Events.On("plugin:reloading", (wailsEvent: unknown) => {
    const ev = wailsEvent as {data?: {name?: string}; name?: string} | undefined;
    const name = ev?.data?.name ?? ev?.name;
    if (!name) {
      return;
    }
    versions.set(name, Date.now());
    for (const key of moduleCache.keys()) {
      if (key.includes(`/${name}/`)) {
        moduleCache.delete(key);
      }
    }
  });
}

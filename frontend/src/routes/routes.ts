import ClusterList from "./ClusterList.svelte";
import ClusterOverview from "./ClusterOverview.svelte";
import ViewListPage from "$lib/realtime/components/ViewListPage.svelte";
import LiveResourceDetailPage from "$lib/realtime/components/detail/LiveResourceDetailPage.svelte";
import ViewEventStreamPage from "$lib/realtime/components/ViewEventStreamPage.svelte";
import PluginManagement from "./PluginManagement.svelte";
import PluginPage from "./PluginPage.svelte";
import PortForwardPage from "./portforwards/PortForwardPage.svelte";
import SettingsPage from "./settings/SettingsPage.svelte";
import {routePatterns} from "$lib/paths";
import ContextKeyed from "./ContextKeyed.svelte";
import {wrap} from "svelte-spa-router/wrap";
import type {Component} from "svelte";

// A page of one context, remounted when the route's context changes.
function keyed(page: Component<{params?: Record<string, string>}>) {
  return wrap({component: ContextKeyed, props: {page}});
}

export const routes = {
  "/": ClusterList,
  "/clusters": ClusterList,
  "/plugins": PluginManagement,
  "/settings": SettingsPage,
  "/settings/*wild": SettingsPage,
  // Before the detail page, whose pattern it fits too.
  [routePatterns.page]: keyed(PluginPage),
  [routePatterns.detail]: keyed(LiveResourceDetailPage),
  [routePatterns.events]: keyed(ViewEventStreamPage),
  [routePatterns.portForwards]: keyed(PortForwardPage),
  [routePatterns.list]: keyed(ViewListPage),
  [routePatterns.cluster]: keyed(ClusterOverview),
  "/c/:ctx/*": keyed(ClusterOverview),
  "*": ClusterList,
};

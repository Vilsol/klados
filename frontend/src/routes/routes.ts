import ClusterList from "./ClusterList.svelte";
import ClusterOverview from "./ClusterOverview.svelte";
import ViewListPage from "$lib/realtime/components/ViewListPage.svelte";
import LiveResourceDetailPage from "$lib/realtime/components/detail/LiveResourceDetailPage.svelte";
import ViewEventStreamPage from "$lib/realtime/components/ViewEventStreamPage.svelte";
import PluginManagement from "./PluginManagement.svelte";
import PortForwardPage from "./portforwards/PortForwardPage.svelte";
import SettingsPage from "./settings/SettingsPage.svelte";
import {routePatterns} from "$lib/paths";

export const routes = {
  "/": ClusterList,
  "/clusters": ClusterList,
  "/plugins": PluginManagement,
  "/settings": SettingsPage,
  "/settings/*wild": SettingsPage,
  [routePatterns.detail]: LiveResourceDetailPage,
  [routePatterns.events]: ViewEventStreamPage,
  [routePatterns.portForwards]: PortForwardPage,
  [routePatterns.list]: ViewListPage,
  [routePatterns.cluster]: ClusterOverview,
  "/c/:ctx/*": ClusterOverview,
};

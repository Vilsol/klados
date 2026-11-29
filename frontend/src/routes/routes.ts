import ClusterList from "./ClusterList.svelte";
import ClusterOverview from "./ClusterOverview.svelte";
import ResourceListRoute from "./ResourceListRoute.svelte";
import ResourceDetailPage from "./ResourceDetailPage.svelte";
import EventStreamPage from "./EventStreamPage.svelte";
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
  [routePatterns.detail]: ResourceDetailPage,
  [routePatterns.events]: EventStreamPage,
  [routePatterns.portForwards]: PortForwardPage,
  [routePatterns.list]: ResourceListRoute,
  [routePatterns.cluster]: ClusterOverview,
  "/c/:ctx/*": ClusterOverview,
};

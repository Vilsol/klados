# What the native client has of the web app

State of 2026-12-23: `integrate20` and the work that closed the small gaps of
section 4 (sparklines, YAML in the bottom panel, kept settings, forms of schemas,
columns of clusters, options of a volume browser pod). Read from the
code and shown by headless runs, not from the word "done" in
`NATIVE_PORT_PLAN.md`. The rows are those of its section 2 (inventory of
2026-12-20) and the browser checks of `e2e/browser.mjs`, those that came since
included.

| Word | Meaning |
|---|---|
| yes | A user finds it and it works; the test shows it |
| partly | What is missing is said |
| **no** | Not there |
| otherwise | On purpose not the same; what is there instead is said |
| building | Not there in this state, and another piece of work builds it now (fonts, budgets and Linux packages; graphs) |
| n/a | A thing of browsers, or of the web app's code, not of its users |

Code is in `internal/native/app` and tests in the same folder if no folder is
given. `ui/…` is `internal/ui/…`, `widgets/…` is `internal/native/widgets/…`.

Two things hold for every "yes": it needs `--allow-writes` wherever it changes a
cluster and `--plugins` wherever a plugin is involved, and it was seen only in
go-gui's headless window. No row says anything of a real display, a GPU, a real
cluster, an input method or a screen reader.

**In short.** Of 111 rows of features 101 are there, 4 in part, 1 is not (settings shared
with the desktop app), 3 are otherwise on purpose and 2 are nothing for this client. Each of the 55 browser checks
that apply headless has its native one. What stands between this and the default is in
section 4.

## 1. Features

### 1.1 Object details (A)

Since the inventory all of these are templates that both frontends draw
(`internal/plugin/ui/builtin`); the Svelte panels are gone.
`TestTemplatesOfKinds` (`detail_test.go`) has every one on its tab with an
object that fills it, the conformance suite compares the models.

| # | Feature | Native | Where | Shown by |
|---|---|---|---|---|
| A01 | Overview: fields, labels and annotations with editing, owners, containers with Logs, Shell and port buttons | yes | `builtin/overview.yaml`, `opened.go` | `TestAUserAtAnOverview`, `TestLinksOfAnOverview` |
| A02 | Deployment details | yes | `builtin/deployment-detail.yaml` | `TestTemplatesOfKinds` |
| A03 | Service endpoints, port-forward of a port | yes | `builtin/service.yaml`, `forwards.go` | `TestTemplatesOfKinds`, `TestForwards_*` |
| A04 | Ingress rules | yes | `builtin/ingress.yaml` | the same |
| A05 | ConfigMap data | yes | `builtin/configmap.yaml` | `TestAUserAtAConfigMap` |
| A06 | Secret data, revealed and copied | yes | `builtin/secret.yaml` | `TestAUserAtASecret` |
| A07 | Node conditions and taints | yes | `builtin/node.yaml` | `TestTemplatesOfKinds` |
| A08 | Node drain | yes | `builtin/drain.yaml` | `TestAUserAtADrain` |
| A09 | RBAC rules | yes | `builtin/rules.yaml` | `TestTemplatesOfKinds` |
| A10 | Role binding | yes | `builtin/binding.yaml` | the same |
| A11 | ServiceAccount tokens and secrets | yes | `builtin/serviceaccount.yaml` | the same |
| A12 | StorageClass parameters | yes | `builtin/sc-parameters.yaml` | the same |
| A13 | CSI driver capabilities | yes | `builtin/csi-capabilities.yaml` | the same |
| A14 | CRD summary | yes | `builtin/crd.yaml` | the same |
| A15 | CRD schema browser | yes | `builtin/crd-schema.yaml` | the same |
| A16 | NetworkPolicy rules | yes | `builtin/netpol.yaml` | the same |
| A17 | EndpointSlice addresses | yes | `builtin/endpointslice.yaml` | the same |
| A18 | ResourceQuota usage | yes | `builtin/resourcequota.yaml` | the same |
| A19 | LimitRange | yes | `builtin/limitrange.yaml` | the same |
| A20 | HPA scaling | yes | `builtin/hpa.yaml` | the same |
| A21 | PDB budget | yes | `builtin/pdb.yaml` | the same |
| A22 | Webhook configurations | yes | `builtin/webhooks.yaml` | the same |
| A23 | Conditions of any kind | yes | `builtin/conditions.yaml` | the same |
| A24 | Pod diagnosis above the tabs | yes | `builtin/pod-diagnosis.yaml`, `detail.go` | `TestAUserAtAnOverview` |
| A25 | Validation warnings | yes | `builtin/warnings.yaml` | conformance `render` |
| A26 | Overview of a cluster | yes | `builtin/cluster.yaml`, `slots.go` | `TestAUserAtTheOverviewOfACluster` |
| A27 | Settings of a plugin | yes; from its template, or a form made of its schema. What the schema refuses is said on the page | `pluginsettings.go`, `ui/prefs/schema.go` | `TestSettings_OfAPlugin`, `TestSettings_OfAPluginWithASchema`, `TestSettings_OfAPluginThatAnotherKladosHas` |

### 1.2 Lists, texts, logs, shells (B)

| # | Feature | Native | Where | Shown by |
|---|---|---|---|---|
| B01 | List: 100,000 rows, sorting, following changes | yes | `ui/list`, `widgets/list` | `TestChecks1To5`; without `-race` over 100,000 pods in `native:test` |
| B01 | Columns: width, order, pin, hide, fit, reset | yes; Name cannot be unpinned, changes hold for one cluster | `ui/list/columns.go`, `overlay.go` | `TestColumns`, `TestColumnCases` (shared with the web) |
| B01 | Columns in a narrow list: status first, namespace last or gone | yes | `ui/list/columns.go` | `TestFitCases` (shared with the web) |
| B01 | Selection, bulk bar, bulk delete | yes; more than the web: labels, scale and restart of many | `change.go`, `ui/shell/change.go` | `TestSelection`, `TestDeleteUnderChurn`, `TestScaleAndLabels` |
| B01 | Row menu | yes; since now also "Show only namespace", the logs of one container and the YAML in the bottom panel, which are clicks on cells and menu items on the web | `change.go` | `TestRowMenu`, `TestRowMenu_ItsNamespaceAndItsContainers` |
| B01 | A click on the namespace, the owner or a container in a row | otherwise: a click on a row opens the row; the three are in its menu | `change.go` | the same, `TestCells` |
| B01 | Search language, suggestions, `column:` | yes | `ui/search`, `widgets/list/filter.go` | `TestGolden_*` (shared cases), `TestTheFilterBox*` |
| B01 | Saved filters | partly: those of `config.json` are there, also what the desktop app saves meanwhile; new ones are kept in this client only | `filters.go` | `TestSavedFilters`, `TestSettings_FollowTheDesktopApp` |
| B01 | Export of what the filter finds, YAML and JSON | yes | `export.go` | `TestExport_*` |
| B01 | Compact rows | yes (palette and column picker) | `keys.go` | `TestColumns` |
| B01 | Status chip, "Load details", metadata first | yes | `ui/list/status.go` | `TestDetails_*`, `TestChecks37To41` |
| B01 | Cells: badge, age, progress, containers, owner, plugin states | yes | `ui/list/cell.go`, `widgets/list` | `TestCells`, `TestEveryCell` |
| B02 | Events of an object | yes | `ui/detail/events.go` | `TestCheck7`, `TestEventsBlock` |
| B03 | Related: what an object owns; Services, Ingresses, HTTPRoutes, autoscalers, disruption budgets and network policies of a workload or pod; the workloads of a Service, an autoscaler or a budget | yes, one template | `plugin/ui/builtin/related.yaml`, `ui/detail` | `TestRelated`, `TestTabsOfKinds` |
| B03 | The pods of a workload and those on a node | yes, one template | `plugin/ui/builtin/pods.yaml` | `TestThePodsOfAWorkload`, `TestThePodsOnANode` |
| B04 | Event stream | yes, by the same `events.Stream` as the web app; filters are not kept between runs, as on the web | `events.go`, `ui/events` | `TestEvents_*` |
| B05 | YAML: read, search, fold, wrap, managed fields, copy, save to a file | yes | `ui/yamlview`, `widgets/editor` | `TestCheck6`, `TestAWholeSession`, `TestExportOfYAML` |
| B05 | YAML: edit, conflict, completion, hover | yes; merges by line where the web only moves the version | `unsaved.go`, `ui/yamledit` | `TestEditAndSave`, `TestEditOfWhatChanges`, `TestEdit_Completes` |
| B05 | YAML: every syntax error, checks against the schema, Format | yes; Format keeps comments and order, which the web loses | `ui/yamledit`, `ui/yamlview` | `TestEdit_Lint`, `FuzzFormat` |
| B06 | Drift | yes; for every kind, where the web has it for custom ones and only if something was applied | `ui/yamlview/drift.go` | `TestDrift` |
| B07 | Logs of a pod: containers, previous, times, from the start, search, formats | yes; keeps lines over a restart, merges all containers by time | `ui/podlogs`, `widgets/logview` | `TestLogsByKeyboard`, `TestFieldsOfALine` |
| B07 | Download of a log | yes; all of it, or the lines that are shown | `savelog.go` | `TestDownloadOfALog` |
| B08 | Logs of a workload, of a Job and of the jobs of a CronJob | yes; pods that come later are there, and a note says which came and went | `ui/podlogs/set.go` | `TestLogsOfAWorkload`, `TestLogsOfACronJob` |
| B09 | Terminal: a click opens the best shell of the container (zsh, bash, ash, sh; `internal/exec`, for both); containers, shells, several, search, sizes, links | yes; programs cannot reach the clipboard | `ui/podshell`, `ui/term` | `TestShellByKeyboard`, `TestAShellOpensForWhoAsks`, `TestNoShellInTheContainer`, `TestWhatAProgramCannotDo`, `TestFullScreenPrograms` |

### 1.3 Charts (C)

| # | Feature | Native | Where | Shown by |
|---|---|---|---|---|
| C01 | Metrics tab: lines, limits, zoom, range, metrics of plugins | yes | `ui/chart`, `ui/usage`, `widgets/chart` | `TestMetricsByKeyboard`, `TestMetrics_*` |
| C02 | Sparklines of CPU and memory in the lists of pods and nodes | yes, and more: they show by themselves where there is a source of metrics, have the present value, sort the whole list (up to 20,000 objects), and have no limit of 200 rows. The web app shows them when chosen, up to 200 rows, and does not sort by them | `ui/usage/rows.go`, `widgets/list/draw.go`, `realtime/view/outside.go`, `services/metrics_usage.go` | `TestUsageInTheLists`, `TestSortByUse`, `TestRows*`, `TestOutside_*`, `TestUsage_*` |
| C03 | Timeline of the events with a range | yes | `widgets/timeline` | `TestEvents_ATimeWithTheMouse`, `TestEvents_ATimeWithTheKeyboard` |

### 1.4 The window and its screens (D)

| # | Feature | Native | Where | Shown by |
|---|---|---|---|---|
| D01 | Start where the last run ended | yes; back and forward too | `restore.go`, `ui/shell` | `TestRestore`, `TestCloseAndComeBack` |
| D02 | Header: cluster, namespaces, connection, plugin widgets; drains under way | yes, the namespaces as the same text field with its list below it; drains are with the operations at the bottom left | `header.go`, `namespaces.go`, `ui/shell/pick.go` | `TestHeader_*`, `TestNamespaces*`, `TestAUserWithAPlugin` |
| D02 | Read-only switched with a click in the header | otherwise: on the page of the settings, by cluster; the header shows how the client was started | `settings.go` | `TestCheck56`, `TestSettings_OfACluster` |
| D03 | Sidebar: groups, custom resources, plugin entries, width, collapse | yes; filter and favourites, which the web has not | `side.go`, `ui/shell/sidebar.go` | `TestSidebar_*` (`IsTheWebApps` compares the groups) |
| D03 | Port-forwards in the sidebar | yes | `side.go`, `forwards.go` | `TestForwards_WhatBecomesOfThem` |
| D04 | Bottom panel: logs, terminal, volume browser | yes; the button for it is on each tab of an object that can go there, as on the web, and in the menu of a row | `bottom.go`, `ui/bottom` | `TestTheWaysToTheBottomPanelAreInView`, `TestTabsOfTheBottomPanel`, `TestLogsInTheBottomPanel` |
| D04 | Bottom panel: YAML | yes; edited there too, one place at a time for each object | `bottom.go`, `unsaved.go` | `TestChecks30And35`, `TestEditInTheBottomPanel`, `TestEditInOnePlace` |
| D04 | Windows of their own | yes, every tab of the bottom panel: logs, terminals, volumes, YAML, also while it is edited. A template has none in the web app either: its log goes to the bottom panel with a button, and from there into a window. Each tab has its button for it. Seen on a headless Wayland and X11 display, not on a real one | `windows.go` | `TestLogsInAWindow`, `TestAShellInAWindow`, `TestEditInAWindow`, `TestAVolumeInAWindow…`, `TestALogOfATemplateBelow` |
| D05 | Command palette | yes; Helm releases and the kinds that the sidebar leaves out were missing until now; objects, places and filters are more than the web has | `ui/shell/palette.go` | `TestPalette_*`, `TestChecksOfHelm` |
| D06 | Help of the shortcuts; the user's own keys | yes, with a search, in two columns, and with the keys of lists, logs, terminals and the YAML; keys are changed here too | `help.go`, `shortcuts.go`, `settinglists.go`, `ui/keys` | `TestHelp`, `TestKeys_*`, `TestSettings_Keys` |
| D07 | Toasts, errors to copy, leftover volume pods | yes; news of what went well are in the status bar | `overlay.go`, `volume.go` | `TestErrors_CanBeCopied`, `TestLeftoverHelperPods` |
| D08 | Page of an object, in a drawer over the list and whole | yes; the list under the drawer keeps its columns as they are, where that of the web lays them out for the room that is left | `view.go`, `detail.go` | `TestAnObjectOpensOverItsList`, `TestAPodByKeyboard`, `TestNothingFlashes`, `TestAnObjectThatGoes` |
| D09 | The 15 actions of the toolbar | yes; drain is a tab | `toolbar.go`, `ui/shell/actions.go` | `TestToolbar_*`, `TestActions_AreTheWebApps` |
| D10 | List of clusters: state, version, provider, connect, disconnect, order | yes; filter and favourites, which the web has not | `clusters.go` | `TestStates`, `TestClusters_FavouritesAndOrder` |
| D10 | Going to a place of a cluster that is not connected connects it: Connecting to X… with Cancel, why it failed with Retry, or that the user disconnected it | yes, in the same words | `ui/shell/shell.go` (`Visit`), `ui/shell/words.go` (`Page`) | `TestVisit`, `TestVisit_EscapeLeavesTheObject`, `TestShell_GoingToAPlaceConnectsItsCluster` |
| D10 | Its columns: choice, width, sorting by any of them, the namespace | yes; begun with those of `config.json`. In a narrow window the less important ones go first | `clustercolumns.go`, `ui/shell/clustercolumns.go` | `TestClusters_Columns` |
| D10 | Kubeconfigs: import of a file or a text, removal, problems | yes; what is added here is known here only. Both say what becomes of the file, delete klados' own copy with the last path to it, and list the copies that were left behind | `clusters.go`, `internal/services/kubeconfig_copies.go` | `TestClusters_AddAndRemoveAKubeconfig`, `TestClusters_ProblemsAndWhatIsKept`, `TestClusters_DeleteACopyThatWasLeft` |
| D10 | Settings kept for a name: Apply to…, Discard | yes, for this client alone: the choice is kept in its session and done again at each start (plan 7.10.2) | `kubeconfigs.go`, `internal/services/parked.go` | `TestClusters_ApplyWhatIsKept`, `TestClusters_ProblemsAndWhatIsKept`, `TestParkedChoices` |
| D11 | Port-forwards: page, dialog, from pods, services, workloads and templates | partly: none starts by itself when its cluster connects, and those of `config.json` are only shown | `forwards.go`, `ui/shell/forwards.go` | `TestForwards_*` |
| D12 | Management of plugins: install from a file or a registry with a login, upgrade, consent, on and off, reload, uninstall, settings | yes | `plugins.go`, `ui/plugins` | `TestAUserManagesAPlugin`, `TestInstallFromARegistryWithALogin` |
| D13 | Settings: general | yes; "At the start" is obeyed, which the web stores and does not read | `settings.go`, `ui/prefs` | `TestSettings_WhereItStarts`, `TestSettings_WithTheKeyboardAlone` |
| D13 | Settings: appearance (theme, accent, text size, colours of containers) | yes | `settings.go`, `look` | `TestAppearance_*`, `TestTextSize_EverythingStaysInItsPlace` |
| D13 | Settings: components, the size of every part of klados (the web app has none) | yes, with a live demo of each ([NATIVE_SIZES.md](NATIVE_SIZES.md)) | `components.go`, `look/sizes.go`, `widgets/gallery` | `TestComponents_*`, `TestEverySizeOfEveryComponent` |
| D13 | Settings: columns, filters | yes | `settinglists.go` | `TestSettings_ColumnsAndFilters` |
| D13 | Settings: keys | yes | `settinglists.go` | `TestSettings_Keys` |
| D13 | Settings: plugins | yes, as A27 | `pluginsettings.go` | `TestSettings_OfAPlugin` |
| D13 | Settings: a cluster (read-only, TLS verification, which this client can only switch on, loading, Prometheus, namespaces, accent, removal) | yes, its name too | `settings.go` | `TestSettings_OfACluster`, `TestSettings_TLSVerification`, `TestCheck46`, `TestCheck56` |
| D13 | Settings: volume browser | yes | `ui/prefs` | `TestSettings_WithTheKeyboardAlone`, `TestAskBeforeAHelperPodIsMade` |
| D14 | Apply a manifest: text, file, clipboard | yes; tries it first and shows what would change. Fields that others manage are taken over, left out, or their object is, for each object or for all. The values of Secrets are hidden until they are asked for | `draft.go`, `draftothers.go`, `ui/manifest` | `TestApply*` |
| D15 | Create an object from a template, with the form of a plugin | yes | `draft.go`, `draftform.go` | `TestCreate*` |
| D16 | Volume browser | yes; the options of one pod from the menu of the claim, the palette, or each time if the settings say to ask | `volume.go`, `ui/volume`, `ui/prefs/once.go` | `TestBrowseAVolume`, `TestAskBeforeAHelperPodIsMade`, `TestBrowseAVolumeWithOtherOptions` |
| D17 | Buttons, inputs, menus, dialogs | yes | `look`, go-gui | all of them |
| D17 | Quitting asks while Helm would be left half done, and about text that is not saved | yes, with the same words about Helm; also about bulk changes, forms and shells | `unsaved.go`, `services.LeftHalfDone` | `TestAUserQuitsWhileHelmIsAtWork` |
| D18 | Light, dark, system, accent | yes | `look` | `TestTheme`, `TestSettings_OfACluster`, contrast tests of `look` |

### 1.5 Logic (E), and what is not needed (F)

| # | Feature | Native | Where |
|---|---|---|---|
| E01 | Client of the Session | n/a, in process | `ui/backend/inproc` |
| E02 to E04 | State of lists, objects, contexts, settings | yes | `ui/list`, `ui/state`, `ui/shell` |
| E05 | Registry of kinds, printer columns | yes, the same code | `internal/resource` |
| E06 | Search language | yes, the same cases | `ui/search` |
| E07, E08 | Helpers of Kubernetes and events | yes, templates and enrichers | `internal/celenv`, `ui/events` |
| E09 | Ages, links, impact of a delete, tree of CRDs, download, clipboard, unsaved edits | yes | `ui/shell`, `ui/state/kinds.go`, `unsaved.go` |
| E10 | Completion from schemas | yes; the web app has it from there (`/ws/yaml`) | `ui/editor/schema` |
| F01 | User interfaces of plugins in JavaScript | otherwise: never run; the page of the plugin says what is missing by it | `plugins.go`, `TestPluginsThatDoNotRun` |
| F02 to F04 | Generated types, browser plumbing, transport | n/a | |

### 1.6 Everywhere

| Feature | Native | Shown by |
|---|---|---|
| Shortcuts by where the keyboard is, the user's own | yes, all 13 of the web and more than 30 others | `TestKeys_*` |
| Colours of the states of containers, theme | yes | `TestAppearance_*`, `TestSettings_*` |
| Clipboard | yes; the primary selection is missing in go-gui | `TestCopyAndPasteInAShell` |
| File dialogs | yes: portal, then zenity or kdialog, then the downloads folder | `TestExport_WithThePortal`, `TestApply_AFile` |
| Links in the browser | yes | `TestCopyAndLinks` |
| What the cluster does not let the user do (RBAC) is off, with the reason | yes; the menu of a row stays as it was opened, and an unknown answer comes with the click | `TestRights_OfAnObject`, `TestRights_InAList`, `TestRights_OfAShell`, `TestRights_OfALog`, `TestRights_OfSomeOfThem` |
| Read-only clusters, while something runs too | yes; what the desktop app sets counts here within seconds, too | `TestAClusterThatIsReadOnly`, `TestReadOnlyEndsAShell`, `TestSettings_OfACluster` |
| Twins: contexts of one name | yes | `TestChecks47To60`, `TestCheck54`, `TestCheck56` |
| Settings kept for a held name | yes: they protect, and the page says why | `TestSettings_ReadOnlyForAHeldName` |
| Outages: last state, retry, no lost writes | yes | `TestAnObjectInAnOutage`, `TestStopAndAnOutage`, `TestMetrics_AnOutage` |
| Settings shared with the desktop app | **one way**, for as long as both may run: `config.json` is followed, also while the client runs, and never written; what is changed here lies over it in `session-native.json` | `TestStart_WritesNothing`, `TestStart_FollowsTheDesktopApp`, `TestSettings_FollowTheDesktopApp` |

### 1.7 What the web app got since the inventory

| Feature | Native | Shown by |
|---|---|---|
| Templates of plugins: tab, field, column, menu, action, command, sidebar, page, header, status bar, card, banner, form of a new object | yes | `TestAUserWithAPlugin`, `TestCreate_WithAFormOfAPlugin` |
| Template of a plugin's settings page | yes | `TestSettings_OfAPlugin` |
| Dialogs, forms, undo, previews of actions | yes | `form_test.go`, `panel_test.go` |
| Charts, paged tables, tables over a view, Markdown, logs and shells in templates | yes | `TestGalleryOf*`, `TestPagedTable`, `TestAUserAtATableOverAView`, `TestAUserAtToolsOfATemplate`, `TestALogAsItsTemplateWantsIt` |
| Operations of plugins and drains on every page | yes | `TestAUserWithTheNodeAnnotator`, `TestAUserAtADrain` |
| Consent to a plugin, again when it asks for more, trust in its JavaScript | yes; the trust is given in the desktop app only | `TestAUserManagesAPlugin`, `TestPluginsThatDoNotRun` |
| Filter by the values of a column | yes | `TestTheFilterBox_ByAColumn` |
| Overview with usage, diagnosis above the tabs, overview of a cluster as templates | yes | `overview_test.go` |
| Panel of kubeconfig problems with kept settings | yes, as D10 | `TestClusters_ApplyWhatIsKept`, `TestClusters_ProblemsAndWhatIsKept` |

## 2. Browser checks

"yes" is a headless native check of the same thing, by role and name or by key; the
test is its proof. "Go" is a test of the services or the engine, which both frontends
use. Those in bold came with this file.

### 2.1 Checks 1 to 65

| # | Check (shortened) | Native | Test |
|---|---|---|---|
| 1 to 5 | 100,000 pods; middle and end; sorts; a filter; pods that go and come | yes | `TestChecks1To5` |
| 6 | The drawer follows its pod and shows it gone | otherwise: text does not change under its reader, a line says that there is a newer one | `TestCheck6` |
| 7 | Events tab, namespaces | yes | **`TestCheck7`** |
| 8 | All that a filter finds is deleted, and nothing else | yes | `TestDeleteUnderChurn` |
| 9 | Export of the filtered view | yes | `TestExport_ToTheDownloads`, `TestExport_WithThePortal` |
| 10 | A dropped stream reconnects | n/a: no stream in process | |
| 11 | The heartbeat drops a silent session | Go | `internal/realtime/session` |
| 12 | One engine, no other list | n/a | |
| 13, 14 | The retired `newListEngine` | Go | `internal/config`, `mise run e2e:migration` |
| 15 | F5 and Ctrl+R do not reload; what has the keyboard gets them | yes | **`TestCheck15`** |
| 16 | In a browser tab they reload | n/a | |
| 17 | A plugin's column after klados' own | yes | **`TestChecks17To19`** |
| 18 | An enricher that never ends | yes; its column goes and a toast says why, where the web keeps the column with dashes | **`TestChecks17To19`** |
| 19 | A plugin without `get` on pods gets none | yes | **`TestChecks17To19`** |
| 20, 21 | A click on a row of a loading list; first rows early | yes | **`TestChecks20To24`** |
| 22 to 24 | No row moves; one sort at the end, not under the pointer; never "empty" | yes | **`TestChecks20To24`** |
| 25 | Scrolled while it loads, the first row stays | yes | **`TestCheck25`** |
| 26 | The chip says trouble when the full sweep fails | yes | `TestDetails_Failing` |
| 27 | Secrets live without what Helm keeps in them | yes | **`TestChecksOfHelm`** |
| 28 | A Secret of Helm shows its key | yes | **`TestChecksOfHelm`** |
| 29 | A label of a Secret is edited, its data stays | yes | `TestEditOfASecret` |
| 30, 35 | YAML of a row, of a Secret too, in the bottom panel | yes; only to be read there | **`TestChecks30And35`** |
| 31 | An edit that lost to another writer | yes | `TestEditOfWhatChanges` |
| 32 | What failed is said in the words of the server | yes | **`TestCheck32`** |
| 33 | The Delete key | yes | `TestDeleteOne` |
| 34 | The row menu stays in the window | yes | `TestRowMenu_InsideTheWindow` |
| 36 | Metadata first: cells wait | yes | `TestDetails_OnTheirWay` |
| 37 to 41 | Nothing moves while the details come; one sort | yes | **`TestChecks37To41`** |
| 42, 44, 45 | Details on demand: said, loaded with the button, by a sort | yes | `TestDetails_OnDemand` |
| 43 | An open pod does not start the full sweep | yes | **`TestCheck43`** |
| 46 | Metadata first set for one cluster keeps filters and columns | yes | **`TestCheck46`** |
| 47 | Twins are listed, told apart by their file | yes | **`TestChecks47To60`** |
| 48 | The palette connects the one picked | yes | **`TestChecks47To60`** |
| 49 | Each twin has its own pods | yes | **`TestChecks47To60`** |
| 50 | A twin's pod opens, and is missing under the other | yes | **`TestChecks47To60`** |
| 51 | A delete is for the one twin | yes | **`TestChecks47To60`** |
| 52 | A tab of the bottom panel names its twin, and says when it is gone | yes | **`TestChecks47To60`** |
| 53 | A save refused by a cluster that became read-only | yes | `TestEditOfAClusterThatBecomesReadOnly` |
| 54 | A plugin's command is about the twin on screen | yes; its row did not name the cluster, now it does | **`TestCheck54`** |
| 55 | The events of a twin show no id | yes | **`TestChecks47To60`** |
| 56 | Favourites and read-only of one twin | yes | **`TestCheck56`** |
| 57 | A URL with a name | Go | `internal/services` |
| 58 | A URL with a name that two have | n/a | |
| 59 | A manifest for a twin that left | yes | **`TestChecks47To60`** |
| 60 | A context that is dropped while its list is open | yes | **`TestChecks47To60`** |
| 61 to 63 | Helm releases: rows, sort, status and chart | yes; **they could not be reached at all until now** | **`TestChecksOfHelm`** |
| 64, 65 | What the Helm view downloads, and the Secrets not | yes | **`TestChecksOfHelm`** |

### 2.2 Checks that came since

| Group | Check (shortened) | Native | Test |
|---|---|---|---|
| consent | A plugin from before klados asked is agreed to with a click | yes | `TestPluginsThatDoNotRun` |
| consent | An upgrade that asks for more waits for a yes | yes | `TestAUserManagesAPlugin` |
| consent | One that asks for nothing new does not ask, an older one does | Go | `internal/services` |
| consent | JavaScript runs only when it is trusted | otherwise: never | `TestPluginsThatDoNotRun` |
| consent | Permissions changed on disk turn a plugin off | Go | `internal/services` |
| consent | A list with the columns of a plugin says so | yes | `TestAUserWithTheNodeAnnotator` |
| templates | The list of clusters loads no renderer | n/a | |
| templates | A column, a tab, a field, an action, a menu entry | yes | `TestAUserWithAPlugin` |
| templates | A click on a cell opens a dialog about the row | yes | `TestAUserWithTheNodeAnnotator` |
| templates | The tab chosen inside a template stays | yes | `TestTabs`, `TestScrollPlaceOfTabs` |
| templates | Read-only turns an action off, with the reason | yes | `TestAnActionWhereNothingMayBeChanged` |
| templates | A plugin loaded anew keeps its tab | yes | `TestAPluginThatIsLoadedAnew` |
| templates | A plugin turned off and on | yes | `TestAUserWithAPlugin` |
| window | Page, sidebar, header, status bar, card, notice | yes | `TestAUserWithAPlugin` |
| window | A list filtered by a plugin's column | yes | `TestTheFilterBox_ByAColumn` (klados' column, the same code) |
| window | Commands by a word; one that asks for its object | yes | `TestAUserWithAPlugin` |
| window | Settings page of a plugin | yes | `TestSettings_OfAPlugin` |
| window | A plugin's form in the create dialog | yes | `TestCreate_WithAFormOfAPlugin` |
| metrics | Charts of a template, shared range and cursor, by keyboard | yes | `TestChartsOfARange`, `TestMetricsByKeyboard` |
| metrics | Nothing asks Prometheus while it is hidden | yes | `TestMetrics_SlowAndHidden`, `TestALogOfATemplateRests` |
| operations | Seen on every page, cancelled | yes | `TestAUserWithTheNodeAnnotator` |
| hostile | The second of a double click is no yes | yes | `TestADoubleClickIsNoYes` |
| hostile | A plugin's page is not from klados' origin | n/a | |
| dialogs | Two steps by keyboard; Escape asks; from tab, field, menu; kept over a reload | yes | `TestAUserAtADialogOfATemplate`, `TestADialogKeepsWhatWasTyped` |
| panels | Overview in the first frame; labels one at a time; diagnosis | yes | `TestTheOverviewComesWhole`, `TestAUserAtAnOverview` |
| panels | Numbers of the overview of a cluster lead to their lists | yes | `TestAUserAtTheOverviewOfACluster` |
| panels | Values of a Secret at the click only, in no log | yes | `TestAUserAtASecret` |
| panels | A schema of 10,000 fields opens level by level | yes | `TestTreeOnDemand`, `TestTemplatesOfKinds` |
| panels | A drain says what it deletes, and asks | yes | `TestAUserAtADrain` |
| panels | A quota, a policy, conditions follow their object | yes | `TestATemplateTab`, `TestAnObjectThatGoes` |
| panels | A ConfigMap of 1,000 keys, one of 1 MB | yes, 300 keys and one long value | `TestAUserAtAConfigMap` |
| panels | Bindings of a ServiceAccount found among all | Go: the host finds them, the native side is not checked by itself | `internal/plugin/ui/builtin` |
| panels | Narrow tables, folding, 1,000 peers, pages of 1,200 subjects | yes | `TestConditionsInANarrowPane`, `TestFoldACard`, `TestShowMore`, `TestPagedTable` |
| panels | A binding leads to its role, a CRD to its kind | yes, links in general | `TestWhereATemplateLeads`, `TestLinksOfAnOverview` |
| panels | Endpoints of a Service follow; port-forward where there is one | yes | `TestTemplatesOfKinds`, `TestForwards_*` |
| list | No title is cut in a narrow window | otherwise: titles are cut with an ellipsis and columns scroll | `TestScrollingSideways` |
| list | A filter by the values of a column | yes | `TestTheFilterBox_ByAColumn` |
| held | Settings kept for a held name protect both contexts | yes | `TestSettings_ReadOnlyForAHeldName`, `internal/services` |
| held | The page of settings says why; the problems panel applies them | yes, for this client alone | `TestSettings_ReadOnlyForAHeldName`, `TestClusters_ApplyWhatIsKept` |
| outage | A dead cluster is shown with its cause, the live one loads | yes | `TestStates`, `TestLive_DeadBesideLive` |
| outage | A cluster that goes silent comes back with its lists | yes | `TestAnObjectInAnOutage`, `TestStates` |

## 3. What this work found and changed

| Found | Now |
|---|---|
| The list of Helm releases could not be reached: discovery does not know it, and the palette had only the kinds of the sidebar | In the palette. Its page has the tabs of the web app (values, manifest, notes, history, resources, hooks), rolls it back, uninstalls it and runs its tests. The list offers to delete none: Helm uninstalls it |
| Kinds that the sidebar leaves out, such as Endpoints, could not be reached either | In the palette |
| A plugin's command did not say which cluster it is about | Its row names it |
| The YAML of an object could not stay on screen beside others | A tab of the bottom panel |
| Resetting the columns of a list emptied those of plugins until it was opened again | They are read as before |
| The clicks on a namespace and on a container of a row had no counterpart | In the menu of the row |
| Logs, a shell or the YAML of another object that a template opens took the user away from where they were | In the bottom panel, as in the web app |
| Keys that the user changed did not reach the windows that were open | They do |
| Another container chosen in a log: until its first line came the keyboard fell back to the list, and Ctrl+F filtered that | It waits in the log |
| “Keep editing” after a click on another row left that row marked as the open one | The row of the open object is |

Seen, and left as it is:

- A cell that has no value ("unavailable", "not loaded" for one column) is silent for
  a screen reader; so is a plugin's cell that only repeats the name, on purpose.

## 4. What stands between this and the default

Ranked by what a user would miss. Sizes are lines of code without tests, estimated
from the web app's and from what the like took here; "building" is work of others
that goes on now.

| | What | Why it matters to a user | Size |
|---|---|---|---|
| 1 | **It is a guest beside the desktop app.** Read-only without `--allow-writes`, no plugins without `--plugins`, `config.json` never written, a session, kubeconfigs and port-forwards of its own | Started as it is, it changes nothing. Whoever switches loses nothing of `config.json`, but what they set, add or save in one client is not in the other, and going back means doing it twice. The step that makes it the only one (write the overlay into the config once, drop the flags) is described in 7.10.2 of the plan and not built | 300 |
| 2 | **Nobody has used it on a real display for long.** Every "yes" above is from a headless window and a synthetic cluster. Open: pace on a GPU with two windows, fractional scale, X11, which window has the keyboard, sleep and wake, real clusters with OIDC and exec plugins | A client that is right in tests and stutters, or opens its window on the wrong screen, is not usable. One to two weeks of the owner, as stage 8 says | 0, and what it finds |
| 3 | **Port-forwards do not come back.** None starts when its cluster connects, those of `config.json` are only shown | In the desktop app a saved forward is there after a start; here somebody starts each one every morning. Right while both clients may run, wrong afterwards: a part of 1 | 50 |
| 4 | **Packages.** Linux has them (`mise run native:packages`: AppImage, deb and rpm; `nix run .#native`), with the fonts inside. For macOS and Windows it compiles (without cgo) and that is all: no package, and nobody has run it | The release of the desktop app has all three | 400, and a run on each |
| 5 | **Input methods** (Wayland and X11) were never tried | Who writes Chinese, Japanese or Korean, or uses a compose key, may not be able to type into a filter or a text | unknown, 0 to 500 |
| 6 | **Screen readers.** On Linux the client can be read and YAML edited over AT-SPI, which its own library confirms with the built client on a virtual display (plan 6.6); Orca was never run ([ten steps](NATIVE_ORCA.md)). On macOS and Windows texts have names and roles alone | Who cannot see the window can do on Linux what the bar of 6.4 asks for, if Orca says what it is given | 0 and what the steps find; 400 for each of the others |
| 7 | **The toolkit is a fork.** 11 changes of go-gui, two of them large (plan 6.6), and one of go-glyph, in forks with versions of their own (plan 5.2). Nothing of it is upstream | A user sees none of it until go-gui moves on and a fix cannot be taken | 0 |
| 8 | **Smaller gaps in daily use**: closed. Volumes have windows of their own, and what the desktop app saves in `config.json` shows here at once | | 0 |
| 9 | **Plugins with JavaScript** show nothing of it, by decision | Somebody with such a plugin loses its views until its author writes templates. klados' own examples have them | an announcement |

Little of this is code. Number 1 (with 3) is what makes it a preview, about 350
lines, and a decision of the owner: from then on the two clients cannot run beside each
other as they do now. Numbers 2 and 4 to 6 are the bar of 6.4 and stage 8, and need
people, machines and time.

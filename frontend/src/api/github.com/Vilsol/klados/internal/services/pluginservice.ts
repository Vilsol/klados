// Web-transport facade for klados.v1.PluginService.

import type { MessageInitShape } from "@bufbuild/protobuf";
import {
    type PluginActionRowSchema,
    type PluginPanelStateSchema,
    PluginRunActionResponse_Refusal as Refusal,
    PluginRunActionResponse_Status as Status,
} from "../../../../../../gen/klados/v1/plugin_pb";
import { plugin, fromJsonBytes, toJsonBytes } from "$lib/transport/clients";
import type { ActionStatus, InstalledPlugin, PluginQuestion, RefusalCode } from "./models";
export type { ActionConfirmation, ActionPreview, Operation, PluginQuestion } from "./models";
export type { Grant as PluginGrant } from "../plugin/models";

/** What klados asks before a plugin may do what it asks for, or what is installed. */
export type PluginAnswer = { question?: PluginQuestion; installed?: InstalledPlugin };

function consentAnswer(r: Awaited<ReturnType<typeof plugin.reviewPlugin>>): PluginAnswer {
    return {
        question: fromJsonBytes(r.questionJson) ?? undefined,
        installed: fromJsonBytes(r.installedJson) ?? undefined,
    };
}

export function InvokeCommand(context: string, pluginName: string, commandID: string) {
    return plugin.invokeCommand({ context, pluginName, commandId: commandID }).then(() => undefined);
}

const actionStatuses: Record<Status, Exclude<ActionStatus, "cancelled">> = {
    [Status.UNSPECIFIED]: "uncertain",
    [Status.OK]: "ok",
    [Status.SENT]: "sent",
    [Status.CONFIRM]: "confirm",
    [Status.REFUSED]: "refused",
    [Status.ERROR]: "error",
    [Status.UNCERTAIN]: "uncertain",
    [Status.RUNNING]: "running",
};
const actionRefusals: Record<Refusal, RefusalCode | ""> = {
    [Refusal.UNSPECIFIED]: "",
    [Refusal.INVALID]: "invalid",
    [Refusal.PLUGIN]: "plugin",
    [Refusal.RELOADED]: "reloaded",
    [Refusal.TEMPLATE]: "template",
    [Refusal.REVISION]: "revision",
    [Refusal.GONE]: "gone",
    [Refusal.AMBIGUOUS]: "ambiguous",
    [Refusal.CONTEXT]: "context",
    [Refusal.UNAVAILABLE]: "unavailable",
    [Refusal.READ_ONLY]: "readOnly",
    [Refusal.PERMISSION]: "permission",
    [Refusal.OBJECT]: "object",
    [Refusal.DISABLED]: "disabled",
    [Refusal.CHANGED]: "changed",
    [Refusal.TYPED]: "typed",
    [Refusal.UNSUPPORTED]: "unsupported",
    [Refusal.BUSY]: "busy",
    [Refusal.EVALUATION]: "evaluation",
    [Refusal.INPUT]: "input",
};

/** An id for one click: the same for a retry of it and for its confirmation. */
export function newInvocation() {
    // crypto.randomUUID exists in secure contexts only, and serve mode is often plain HTTP.
    return Array.from(crypto.getRandomValues(new Uint8Array(16)), (b) => b.toString(16).padStart(2, "0")).join("");
}

function actionAnswer(r: Awaited<ReturnType<typeof plugin.runAction>>) {
    return {
        status: actionStatuses[r.status] ?? "uncertain",
        refusal: actionRefusals[r.refusal] ?? "",
        message: r.message,
        confirmation: fromJsonBytes(r.confirmationJson),
        perform: fromJsonBytes(r.performJson),
        success: fromJsonBytes(r.successJson),
        undoSeconds: r.undoSeconds,
        fieldErrors: r.fieldErrors,
        operation: r.operationId,
    };
}
export type ActionAnswer = ReturnType<typeof actionAnswer>;

type Panel = MessageInitShape<typeof PluginPanelStateSchema>;
type Confirmed = { invocation: string; confirms?: string };
export type RunRequest = Confirmed & {
    panel: Panel;
    action: string;
    row?: MessageInitShape<typeof PluginActionRowSchema>;
    /** The selected rows, for a bulk action. */
    rows?: MessageInitShape<typeof PluginActionRowSchema>[];
    /** The invocation that this goes on after: its `success.next` is the action. */
    after?: string;
    input?: Record<string, unknown>;
    typed?: string;
};
export type UndoRequest = Confirmed & { undoes: string };

function actionRequest({ invocation, panel, action, row, rows = [], after = "", input, confirms = "", typed = "" }: RunRequest) {
    return { invocationId: invocation, panel, action, row, rows, after, inputJson: toJsonBytes<unknown>(input), confirms, typed };
}

/**
 * Does what the user chose in a plugin's panel (docs/PLUGIN_UI.md, 4.10.5).
 * With status "confirm" nothing happened yet: show `confirmation`, then call
 * again with the same request, `confirms: confirmation.id` and, where asked for,
 * `typed`. The answer may be another question, with an id of its own. If the
 * call itself fails, the action may have run: the same request again tells.
 * With `undoSeconds`, what was done can be reverted for so long (UndoAction).
 * `success.toast` says first, in klados' words, what changed on the cluster.
 * With `success.next` the click goes on: call again at once with a new
 * `invocation`, that as the `action`, and this one's invocation as `after`.
 * With status "running" it goes on as the operation of that id (ListOperations).
 */
export function RunAction(request: RunRequest): Promise<ActionAnswer> {
    return plugin.runAction(actionRequest(request)).then(actionAnswer);
}

/**
 * Reverts the invocation `undoes`, as an action of its own: `invocation` is a
 * new id, and the answer is RunAction's, a question included: klados asks when
 * what the plugin calls undo does not bring back what was there.
 */
export function UndoAction({ invocation, undoes, confirms = "" }: UndoRequest): Promise<ActionAnswer> {
    return plugin.runAction({ invocationId: invocation, undoes, confirms }).then(actionAnswer);
}

/**
 * What confirming would change, for a question whose `preview` is set: the
 * request that confirms it, or UndoAction's. Changes nothing. It may take
 * seconds: show the question first, and ask for a preview only for one that is
 * shown. With a status other than "ok" there is no
 * preview, and `message` says why.
 */
export function PreviewAction(request: RunRequest | UndoRequest) {
    return plugin
        .previewAction("undoes" in request ? { invocationId: request.invocation, undoes: request.undoes, confirms: request.confirms } : actionRequest(request))
        .then((r) => ({ ...actionAnswer(r), preview: fromJsonBytes(r.previewJson) }));
}

/**
 * The whole of a text that a panel's model has the beginning of: a code block's
 * with `size`, by its key `k`. Rejects when the state `panel` names is not known
 * any more; ask with the revision that is shown by then.
 */
export function PanelText(panel: Panel, key: string) {
    return plugin.panelText({ panel, key }).then((r) => r.text);
}

/**
 * A value of a Secret, in base64, that the state `panel` names offers to reveal.
 * Only for the user's click: the server writes down each call. `copy` says that
 * it goes to the clipboard and is not shown.
 */
export function RevealSecret(panel: Panel, secret: { namespace?: string; name?: string; key?: string; copy: boolean }) {
    return plugin.revealSecret({ panel, ...secret }).then((r) => r.base64);
}

/**
 * The operations of all plugins: those that run and the last that ended, the
 * newest first. The event plugin:operations says that they changed.
 */
export function ListOperations() {
    return plugin.listOperations({}).then((r) => fromJsonBytes(r.resultJson) ?? []);
}

/** Has an operation stop when the step in progress is done; one that ended stays as it is. */
export function CancelOperation(id: string) {
    return plugin.cancelOperation({ id }).then(() => undefined);
}

export function ReloadPluginManual(name: string) {
    return plugin.reloadPluginManual({ name }).then(() => undefined);
}

export function EnablePlugin(name: string) {
    return plugin.enablePlugin({ name }).then(() => undefined);
}

export function DisablePlugin(name: string) {
    return plugin.disablePlugin({ name }).then(() => undefined);
}

export function UninstallPlugin(name: string) {
    return plugin.uninstallPlugin({ name }).then(() => undefined);
}

export function InstallPlugin(path: string) {
    return plugin.installPlugin({ path }).then(consentAnswer);
}

/**
 * Web-only: install a plugin archive uploaded from the browser.
 */
export function InstallPluginArchive(data: Uint8Array<ArrayBuffer>, name: string) {
    return plugin.installPlugin({ archiveData: data, archiveName: name }).then(consentAnswer);
}

export function ReviewPlugin(name: string) {
    return plugin.reviewPlugin({ name }).then(consentAnswer);
}

export function AgreeToPlugin(id: string, components: boolean) {
    return plugin.agreeToPlugin({ id, components }).then(consentAnswer);
}

/**
 * Has the lists of a kind show klados' own columns, whatever a plugin's descriptor says, or the plugin's again.
 */
export function UseKladosColumns(gvr: string, on: boolean) {
    return plugin.useKladosColumns({ gvr, on }).then(() => undefined);
}

export function DeclinePlugin(id: string) {
    return plugin.declinePlugin({ id }).then(() => undefined);
}

export function TrustPluginComponents(name: string, on: boolean) {
    return plugin.trustPluginComponents({ name, on }).then(() => undefined);
}

export function DevelopPlugin(name: string, on: boolean) {
    return plugin.developPlugin({ name, on }).then(() => undefined);
}

export function SaveRegistryCredentials(host: string, username: string, password: string) {
    return plugin.saveRegistryCredentials({ host, username, password }).then(() => undefined);
}

export function AddInsecureRegistry(host: string) {
    return plugin.addInsecureRegistry({ host }).then(() => undefined);
}

export function GetPluginStorageKey(pluginName: string, key: string) {
    return plugin.getPluginStorageKey({ pluginName, key }).then((r) => r.value);
}

export function SetPluginStorageKey(pluginName: string, key: string, value: string) {
    return plugin.setPluginStorageKey({ pluginName, key, value }).then(() => undefined);
}

export function DeletePluginStorageKey(pluginName: string, key: string) {
    return plugin.deletePluginStorageKey({ pluginName, key }).then(() => undefined);
}

export function ListPlugins() {
    return plugin.listPlugins({}).then((r) => fromJsonBytes(r.resultJson) ?? []);
}

export function GetPluginDescriptors() {
    return plugin.getPluginDescriptors({}).then((r) => fromJsonBytes(r.resultJson) ?? []);
}

export function GetPluginSidebarEntries() {
    return plugin.getPluginSidebarEntries({}).then((r) => fromJsonBytes(r.resultJson) ?? []);
}

export function GetPluginDetailTabs() {
    return plugin.getPluginDetailTabs({}).then((r) => fromJsonBytes(r.resultJson) ?? []);
}

export function GetPluginCommands() {
    return plugin.getPluginCommands({}).then((r) => fromJsonBytes(r.resultJson) ?? []);
}

export function GetPluginOverviewFields(gvr: string) {
    return plugin.getPluginOverviewFields({ gvr }).then((r) => fromJsonBytes(r.resultJson) ?? []);
}

export function GetPluginListColumns(gvr: string) {
    return plugin.getPluginListColumns({ gvr }).then((r) => fromJsonBytes(r.resultJson) ?? []);
}

export function GetPluginContextMenuItems(gvr: string) {
    return plugin.getPluginContextMenuItems({ gvr }).then((r) => fromJsonBytes(r.resultJson) ?? []);
}

export function GetPluginHeaderWidgets() {
    return plugin.getPluginHeaderWidgets({}).then((r) => fromJsonBytes(r.resultJson) ?? []);
}

export function GetPluginStatusBarWidgets() {
    return plugin.getPluginStatusBarWidgets({}).then((r) => fromJsonBytes(r.resultJson) ?? []);
}

export function GetPluginSettings(name: string) {
    return plugin.getPluginSettings({ name }).then((r) => r.value);
}

export function SetPluginSettings(name: string, settingsJSON: string) {
    return plugin.setPluginSettings({ name, settingsJson: settingsJSON }).then(() => undefined);
}

export function GetPluginSettingsSchema(name: string) {
    return plugin.getPluginSettingsSchema({ name }).then((r) => r.value);
}

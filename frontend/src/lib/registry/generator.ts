import type { APIResource } from "$api/github.com/Vilsol/klados/internal/cluster/index.js";
import {
  type Descriptor,
  type Column,
  type Action,
  type OverviewField,
  RenderType as BindingRenderType,
} from "$api/github.com/Vilsol/klados/internal/resource/index.js";
import {jsonPathToCEL, scaleReplicasPathToCEL} from "./jsonpath";

export {jsonPathToCEL};

const UNIVERSAL_PANELS = [
  "overview",
  "yaml",
  "events",
  "conditions",
  "metadata",
  "related",
  "drift",
];

export function crdTypeToRenderType(t: string): BindingRenderType {
  switch (t) {
    case "date":
      return BindingRenderType.RenderAge;
    case "boolean":
      return BindingRenderType.RenderBadge;
    default:
      return BindingRenderType.RenderText;
  }
}

/** Build a Descriptor from an enriched APIResource (discovery payload). */
export function generateDescriptor(r: APIResource): Omit<Descriptor, "available"> & {columns: Column[]} {
  const [group, version, resourceName] = splitGVR(r.gvr);

  const columns: Column[] = [];
  columns.push({ name: "Name", expr: "metadata.name", renderType: BindingRenderType.RenderText });
  if (r.namespaced) {
    columns.push({ name: "Namespace", expr: "metadata.namespace", renderType: BindingRenderType.RenderText });
  }

  const existingNames = new Set(columns.map((c) => c.name));
  existingNames.add("Age");
  for (const pc of r.printerColumns ?? []) {
    const expr = jsonPathToCEL(pc.jsonPath);
    if (!expr) continue;
    if (existingNames.has(pc.name)) continue;
    columns.push({
      name: pc.name,
      expr,
      renderType: crdTypeToRenderType(pc.type),
      hidden: (pc.priority ?? 0) > 0,
    });
    existingNames.add(pc.name);
  }

  if (r.subresources?.scale) {
    const specPath = scaleReplicasPathToCEL(r.scaleSpec?.specReplicasPath ?? ".spec.replicas");
    if (!existingNames.has("Replicas") && specPath) {
      columns.push({ name: "Replicas", expr: specPath, renderType: BindingRenderType.RenderText });
      existingNames.add("Replicas");
    }
  }

  // Age always sits last so printer columns and Replicas don't push it inward.
  columns.push({ name: "Age", expr: "metadata.creationTimestamp", renderType: BindingRenderType.RenderAge });

  const panels = [...UNIVERSAL_PANELS];
  if (r.subresources?.status) panels.push("status");

  const actions: Action[] = [
    { name: "edit-yaml", label: "Edit YAML" },
    { name: "delete", label: "Delete" },
  ];
  if (r.subresources?.scale) {
    actions.unshift({ name: "scale", label: "Scale" });
  }

  const overviewFields: OverviewField[] = [];
  if (r.namespaced) {
    overviewFields.push({ label: "Namespace", expr: "metadata.namespace", renderType: BindingRenderType.RenderText });
  }
  overviewFields.push({ label: "Age", expr: "metadata.creationTimestamp", renderType: BindingRenderType.RenderAge });

  return {
    group,
    version,
    resource: resourceName,
    kind: r.kind,
    columns,
    overviewFields,
    detailPanels: panels,
    actions,
    clusterScoped: !r.namespaced,
  };
}

function splitGVR(gvr: string): [string, string, string] {
  const lastDot = gvr.lastIndexOf(".");
  const secondLast = gvr.lastIndexOf(".", lastDot - 1);
  if (secondLast === -1) return ["", "", gvr];
  const group = gvr.slice(0, secondLast);
  const version = gvr.slice(secondLast + 1, lastDot);
  const resourceName = gvr.slice(lastDot + 1);
  return [group, version, resourceName];
}

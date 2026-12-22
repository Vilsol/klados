package store

import (
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/Vilsol/klados/internal/realtime"
)

type nsName struct{ ns, name string }

type contextGVR struct{ context, gvr string }

// ValidGVR reports whether gvr is a resource in its one spelling
// (realtime.ParseGVR), so that none has two Stores.
func ValidGVR(gvr string) bool {
	_, err := realtime.ParseGVR(gvr)
	return err == nil
}

// parseGroupResource splits a valid GVR into its API group and resource.
func parseGroupResource(gvr string) schema.GroupResource {
	i := strings.LastIndexByte(gvr, '.')
	j := strings.LastIndexByte(gvr[:i], '.')
	group := gvr[:j]
	if group == "core" {
		group = ""
	}
	return schema.GroupResource{Group: group, Resource: gvr[i+1:]}
}

// selectorFields lists the field selector fields internal consumers may use
// per GVR, beyond metadata.name and metadata.namespace, which every kind
// supports. They are the fields the API server itself indexes.
var selectorFields = map[string][]string{
	"core.v1.pods": {"spec.nodeName", "spec.restartPolicy", "spec.schedulerName", "spec.serviceAccountName",
		"spec.hostNetwork", "status.phase", "status.podIP", "status.nominatedNodeName"},
	"core.v1.events": {"involvedObject.kind", "involvedObject.namespace", "involvedObject.name",
		"involvedObject.uid", "involvedObject.apiVersion", "involvedObject.resourceVersion",
		"involvedObject.fieldPath", "reason", "reportingComponent", "source", "type"},
	"events.k8s.io.v1.events": {"regarding.kind", "regarding.namespace", "regarding.name", "regarding.uid",
		"regarding.apiVersion", "regarding.resourceVersion", "regarding.fieldPath", "reason",
		"reportingController", "type"},
	"core.v1.secrets":                {"type"},
	"core.v1.nodes":                  {"spec.unschedulable"},
	"core.v1.namespaces":             {"status.phase"},
	"core.v1.replicationcontrollers": {"status.replicas"},
	"apps.v1.replicasets":            {"status.replicas"},
	"batch.v1.jobs":                  {"status.successful"},
	"certificates.k8s.io.v1.certificatesigningrequests": {"spec.signerName"},
}

func validateKey(gvr, fieldSelector string) error {
	if !ValidGVR(gvr) {
		return realtime.Errorf(realtime.CodeInvalidArgument, "malformed GVR %q", gvr)
	}
	if fieldSelector == "" {
		return nil
	}
	sel, err := fields.ParseSelector(fieldSelector)
	if err != nil {
		return realtime.Errorf(realtime.CodeInvalidArgument, "malformed field selector %q: %v", fieldSelector, err)
	}
	for _, req := range sel.Requirements() {
		if req.Field == "metadata.name" || req.Field == "metadata.namespace" || slices.Contains(selectorFields[gvr], req.Field) {
			continue
		}
		return realtime.Errorf(realtime.CodeInvalidArgument, "field selector %q is not supported for %s", req.Field, gvr)
	}
	return nil
}

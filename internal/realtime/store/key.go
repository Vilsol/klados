package store

import (
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/Vilsol/klados/internal/realtime"
)

type nsName struct{ ns, name string }

type contextGVR struct{ context, gvr string }

// ValidGVR accepts only the one spelling discovery gives a resource: group
// ("core" for the empty group), version and resource, each lowercase DNS
// syntax. Anything looser names one resource several ways, because client-go
// lowercases the resource and path-joins the version: "core.v1.Secrets" and
// "core.v1/.secrets" both reach /api/v1/secrets, each under a Store of its
// own.
func ValidGVR(gvr string) bool {
	i := strings.LastIndexByte(gvr, '.')
	if i < 0 {
		return false
	}
	j := strings.LastIndexByte(gvr[:i], '.')
	if j < 0 {
		return false
	}
	return len(validation.IsDNS1123Subdomain(gvr[:j])) == 0 &&
		len(validation.IsDNS1123Label(gvr[j+1:i])) == 0 &&
		len(validation.IsDNS1123Label(gvr[i+1:])) == 0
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

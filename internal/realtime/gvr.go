package realtime

import (
	"fmt"
	"strings"

	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
)

// ParseGVR reads a resource as klados writes it, "apps.v1.deployments" or
// "core.v1.pods", from the right: groups have dots. It accepts only the one
// spelling that discovery gives a resource: group ("core" for the empty
// group), version and resource, each lowercase DNS syntax. Anything looser
// names one resource several ways, because client-go lowercases the resource
// and path-joins the rest: "core.v1.Secrets", ".v1.secrets" and
// "core.v1/.secrets" all reach /api/v1/secrets, past whoever compares the text
// with "core.v1.secrets".
func ParseGVR(gvr string) (schema.GroupVersionResource, error) {
	i := strings.LastIndexByte(gvr, '.')
	j := strings.LastIndexByte(gvr[:max(i, 0)], '.')
	if j < 0 || len(validation.IsDNS1123Subdomain(gvr[:j])) > 0 || len(validation.IsDNS1123Label(gvr[j+1:i])) > 0 || len(validation.IsDNS1123Label(gvr[i+1:])) > 0 {
		return schema.GroupVersionResource{}, fmt.Errorf("malformed GVR %q", gvr)
	}
	group := gvr[:j]
	if group == "core" {
		group = ""
	}
	return schema.GroupVersionResource{Group: group, Version: gvr[j+1 : i], Resource: gvr[i+1:]}, nil
}

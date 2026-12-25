package synthetic

import (
	"io"
	"net/http"
	"slices"
	"strings"

	authv1 "k8s.io/api/authorization/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/scheme"
)

// Rules are what the user of the fake API server may do, as the rules of RBAC
// say it.
type Rules struct {
	// Everywhere holds in every namespace and for kinds without, In in one.
	Everywhere []authv1.ResourceRule            `json:"everywhere"`
	In         map[string][]authv1.ResourceRule `json:"in"`
	// Webhook: something else decides as well, so that a review of the rules is
	// incomplete and shows none.
	Webhook bool `json:"webhook"`
	// NoReviews: the server refuses to say.
	NoReviews bool `json:"noReviews"`
}

// Restrict has the API server go by rules from now on, nil for anything goes.
func (c *Cluster) Restrict(rules *Rules) { c.rules.Store(rules) }

func (r *Rules) allow(a authv1.ResourceAttributes) bool {
	resource := a.Resource
	if a.Subresource != "" {
		resource += "/" + a.Subresource
	}
	has := func(list []string, want string) bool {
		return slices.Contains(list, "*") || slices.Contains(list, want)
	}
	return slices.ContainsFunc(slices.Concat(r.Everywhere, r.In[a.Namespace]), func(r authv1.ResourceRule) bool {
		return has(r.Verbs, a.Verb) && has(r.APIGroups, a.Group) && (has(r.Resources, resource) || a.Subresource != "" && slices.Contains(r.Resources, "*/"+a.Subresource)) && (len(r.ResourceNames) == 0 || slices.Contains(r.ResourceNames, a.Name))
	})
}

func (c *Cluster) review(w http.ResponseWriter, r *http.Request) {
	rules := c.rules.Load()
	if rules == nil {
		all := []string{"*"}
		rules = &Rules{Everywhere: []authv1.ResourceRule{{Verbs: all, APIGroups: all, Resources: all}}}
	}
	switch which := r.PathValue("review"); {
	case rules.NoReviews:
		writeStatus(w, apierrors.NewForbidden(schema.GroupResource{Group: authv1.GroupName, Resource: which}, "", nil))
	case which == "selfsubjectrulesreviews":
		var review authv1.SelfSubjectRulesReview
		decode(r, &review)
		if review.Status.Incomplete = rules.Webhook; !rules.Webhook {
			review.Status.ResourceRules = slices.Concat(rules.Everywhere, rules.In[review.Spec.Namespace])
		}
		writeJSON(w, http.StatusCreated, review)
	case which == "selfsubjectaccessreviews":
		var review authv1.SelfSubjectAccessReview
		decode(r, &review)
		review.Status.Allowed = review.Spec.ResourceAttributes != nil && rules.allow(*review.Spec.ResourceAttributes)
		writeJSON(w, http.StatusCreated, review)
	default:
		http.NotFound(w, r)
	}
}

// decode reads what a typed client sent, which may be protobuf.
func decode(r *http.Request, into runtime.Object) {
	if body, err := io.ReadAll(r.Body); err == nil {
		_, _, _ = scheme.Codecs.UniversalDeserializer().Decode(body, nil, into)
	}
}

// authorize refuses what the rules do not allow.
func (c *Cluster) authorize(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if rules := c.rules.Load(); rules != nil {
			if a := attributes(r); a.Resource != "" && a.Group != authv1.GroupName && !rules.allow(a) {
				writeStatus(w, apierrors.NewForbidden(schema.GroupResource{Group: a.Group, Resource: a.Resource}, a.Name, nil))
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// attributes are what a request is judged by; none for one that is about no
// object.
func attributes(r *http.Request) (a authv1.ResourceAttributes) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	switch {
	case len(parts) > 2 && parts[0] == "api":
		parts = parts[2:]
	case len(parts) > 3 && parts[0] == "apis":
		a.Group, parts = parts[1], parts[3:]
	default:
		return a
	}
	if parts[0] == "namespaces" && len(parts) > 1 {
		if a.Namespace = parts[1]; len(parts) > 2 {
			parts = parts[2:]
		}
	}
	parts = append(parts, "", "")
	a.Resource, a.Name, a.Subresource = parts[0], parts[1], parts[2]
	a.Verb = map[string]string{http.MethodGet: "get", http.MethodPost: "create", http.MethodPut: "update", http.MethodPatch: "patch", http.MethodDelete: "delete"}[r.Method]
	if a.Verb == "get" && a.Name == "" {
		if a.Verb = "list"; r.URL.Query().Get("watch") != "" {
			a.Verb = "watch"
		}
	}
	return a
}

package cluster

import (
	"context"

	"github.com/Vilsol/slox"
	authv1 "k8s.io/api/authorization/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// rulesNamespace is whose rules klados reads of every cluster on screen: for
// where a list may be read (RealtimeInfo.ListAccess), and for the kinds without
// namespaces (Manager.May).
const rulesNamespace = "kube-system"

// PermissionSet holds the result of a SelfSubjectRulesReview: what the user may
// do in one namespace, and thereby in every one.
type PermissionSet struct {
	Rules    []authv1.ResourceRule
	Inferred bool // true = RulesReview failed; assume full access
	// Incomplete: the authorizer could not list every rule, so a missing
	// rule proves nothing.
	Incomplete bool
}

// CheckAccess performs a SelfSubjectAccessReview for (verb, group, resource) in
// the given namespace and returns the API server's allow decision. Errors are
// returned to the caller — unlike FetchPermissions, this is not "fail open":
// callers that need a verb-level RBAC gate should treat errors as a deny.
func (m *Manager) CheckAccess(ctx context.Context, contextName, namespace, verb, group, resource string) (bool, error) {
	conn, err := m.GetConnection(contextName)
	if err != nil {
		return false, err
	}
	return conn.reviewAccess(ctx, &authv1.ResourceAttributes{Namespace: namespace, Verb: verb, Group: group, Resource: resource})
}

func (conn *Connection) reviewAccess(ctx context.Context, what *authv1.ResourceAttributes) (bool, error) {
	review := &authv1.SelfSubjectAccessReview{Spec: authv1.SelfSubjectAccessReviewSpec{ResourceAttributes: what}}
	result, err := conn.Clientset.AuthorizationV1().SelfSubjectAccessReviews().Create(ctx, review, metav1.CreateOptions{})
	if err != nil {
		return false, err
	}
	return result.Status.Allowed, nil
}

// FetchPermissions calls SelfSubjectRulesReview in a namespace.
// Any error (including 403 or unsupported API) results in Inferred: true so the
// UI defaults to full access rather than silently locking the user out.
func FetchPermissions(ctx context.Context, client kubernetes.Interface, namespace string) PermissionSet {
	review := &authv1.SelfSubjectRulesReview{
		Spec: authv1.SelfSubjectRulesReviewSpec{
			Namespace: namespace,
		},
	}

	result, err := client.AuthorizationV1().SelfSubjectRulesReviews().Create(ctx, review, metav1.CreateOptions{})
	if err != nil {
		slox.Warn(ctx, "SelfSubjectRulesReview failed, assuming full access", "error", err)
		return PermissionSet{Inferred: true}
	}

	return PermissionSet{
		Rules:      result.Status.ResourceRules,
		Inferred:   false,
		Incomplete: result.Status.Incomplete,
	}
}

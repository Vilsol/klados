package services

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/Vilsol/klados/internal/cluster"
	"github.com/Vilsol/klados/internal/resource"
)

// Trial is what applying an object would do.
type Trial struct {
	// Live is the object as it is, nil if there is none.
	Live map[string]any
	// Result is what it would be, with the Conflicts taken over.
	Result map[string]any
	// Conflicts are the fields to be changed that others manage, and Ticket is the
	// answer that they are to be taken over (OthersError).
	Conflicts []FieldConflict
	Ticket    string
	// Open are the Conflicts of a Secret with its values, for a user who asks for them.
	Open []FieldConflict
}

// FieldConflict is a field, as "spec.replicas", and who manages it.
type FieldConflict struct {
	Field   string `json:"field"`
	Manager string `json:"manager"`
	// From is the value as it is and To as it would be, as JSON, "" for none.
	From string `json:"from,omitempty"`
	To   string `json:"to,omitempty"`
	// Hidden: they differ, and are not shown: those of a Secret, what may not be read,
	// and a field that only another version of the kind has.
	Hidden bool `json:"hidden,omitempty"`
	// Unnamed: the object to be applied has no field of that name, as only another
	// version of the kind does. It can be taken over, and not left out.
	Unnamed bool `json:"unnamed,omitempty"`
}

// OthersError is an object that was not applied, as it would change fields that
// others manage. The user is to be asked about it.
type OthersError struct {
	Conflicts []FieldConflict `json:"conflicts,omitempty"`
	// Ticket is the answer that they are to be taken over. It stands for these
	// fields, their managers and their values, and is good for nothing else.
	Ticket string `json:"ticket,omitempty"`
	err    error
}

func (q *OthersError) Error() string {
	return "it would change fields that others manage: " + Others(q.Conflicts)
}
func (q *OthersError) Unwrap() error { return q.err }

// Others names fields by who manages them: "hpa: spec.replicas".
func Others(all []FieldConflict) string {
	const most = 6
	var out []string
	for n, c := range all {
		if n == most {
			out = append(out, fmt.Sprintf("and %d more", len(all)-most))
			break
		}
		if n > 0 && all[n-1].Manager == c.Manager {
			out[len(out)-1] += ", " + c.Field
		} else {
			out = append(out, c.Manager+": "+c.Field)
		}
	}
	return strings.Join(out, "; ")
}

// TryApply asks the cluster what ApplyObject would do, which changes nothing. An
// *UntriedError comes with what there is.
func (s *ResourceService) TryApply(contextName, gvr string, obj map[string]any) (Trial, error) {
	ctx := cluster.DryRuns(s.ctx)
	obj = asStored(gvr, obj)
	var t Trial
	namespace, name := namesOf(obj)
	live, err := s.engine.GetRaw(ctx, contextName, gvr, namespace, name)
	if err != nil && !apierrors.IsNotFound(err) {
		return t, err
	}
	t.Live = live
	if err := s.canTry(contextName, gvr); err != nil {
		return t, err
	}
	try := func(force bool) error {
		t.Result, err = s.engine.ServerSideApply(ctx, contextName, gvr, obj, metav1.PatchOptions{DryRun: []string{metav1.DryRunAll}, Force: &force})
		return err
	}
	err = try(false)
	if q := questionOf(gvr, live, obj, err); q != nil {
		t.Conflicts, t.Ticket = q.Conflicts, q.Ticket
		if gvr == gvrSecrets {
			t.Open = opened(q.Conflicts, live, obj)
		}
		err = try(true)
	}
	return t, err
}

// ApplyObject applies one object, on the server side, and returns it as it is then. If it would change fields that others manage, the
// error is an *OthersError, unless the answer has the ticket of just that. The fields
// that it leaves out are not in obj any more.
func (s *ResourceService) ApplyObject(contextName, gvr string, obj map[string]any, answer ManifestAnswer) (map[string]any, error) {
	return writeObject(s, contextName, "applying a manifest", func(s *ResourceService, id string) (map[string]any, error) {
		return s.applyAgreed(id, gvr, asStored(gvr, obj), answer)
	})
}

// mostChanges is how often an object may change while its fields are taken over.
const mostChanges = 5

// ErrGone is of an object that would be made without the fields that were left out.
var ErrGone = errors.New("it was deleted since klados asked, and is not made again without the fields that were left out; apply it again to make it with all of them")

func (s *ResourceService) applyAgreed(id, gvr string, obj map[string]any, answer ManifestAnswer) (stored map[string]any, err error) {
	namespace, name := namesOf(obj)
	apply := func(ctx context.Context, obj map[string]any, force bool, dryRun ...string) {
		stored, err = s.engine.ServerSideApply(ctx, id, gvr, obj, metav1.PatchOptions{Force: &force, DryRun: dryRun})
	}
	// Whether the ticket is still good is asked of a trial, where there may be one.
	tries := answer.Ticket != "" && s.canTry(id, gvr) == nil
	for range mostChanges {
		live, unread := s.engine.GetRaw(s.ctx, id, gvr, namespace, name)
		sent := obj
		if len(answer.Left) > 0 {
			if apierrors.IsNotFound(unread) {
				return nil, ErrGone
			} else if unread != nil {
				return nil, fmt.Errorf("klados cannot tell whether it is still there, and does not make it without the fields that were left out: %w", unread)
			}
			// The API server makes no object for a request that has the uid of one.
			sent = withMeta(obj, live, "uid")
		}
		if tries {
			apply(cluster.DryRuns(s.ctx), sent, false, metav1.DryRunAll)
		} else {
			apply(s.ctx, sent, false)
		}
		q := questionOf(gvr, live, obj, err)
		switch {
		case q != nil && q.Ticket != answer.Ticket:
			return nil, q
		case q != nil:
			// Only over the version that was compared.
			apply(s.ctx, withMeta(sent, live, "resourceVersion"), true)
		case tries && err == nil: // the others gave the fields up
			apply(s.ctx, sent, false)
		}
		if apierrors.IsConflict(err) && (answer.Ticket != "" || len(answer.Left) > 0) {
			continue
		}
		if err != nil {
			return nil, err
		}
		return stored, nil
	}
	return nil, err
}

// asStored is obj with the stringData of a Secret in its data, where the API server
// puts it only after it looked for conflicts.
func asStored(gvr string, obj map[string]any) map[string]any {
	texts, _, err := unstructured.NestedStringMap(obj, "stringData")
	data, isMap := obj["data"].(map[string]any)
	if gvr != gvrSecrets || err != nil || len(texts) == 0 || !isMap && obj["data"] != nil {
		return obj
	}
	obj, data = maps.Clone(obj), maps.Clone(data)
	if data == nil {
		data = map[string]any{}
	}
	for key, text := range texts {
		data[key] = base64.StdEncoding.EncodeToString([]byte(text))
	}
	delete(obj, "stringData")
	obj["data"] = data
	return obj
}

// withMeta is obj with a field of live's metadata, by which the API server refuses it
// if that is another one by now. One that obj has already stays.
func withMeta(obj, live map[string]any, field string) map[string]any {
	value, _, _ := nestedString(live, "metadata", field)
	meta, _ := obj["metadata"].(map[string]any)
	if value == "" || meta[field] != nil {
		return obj
	}
	obj, meta = maps.Clone(obj), maps.Clone(meta)
	meta[field] = value
	obj["metadata"] = meta
	return obj
}

// ManifestAnswer is what the user said of an object with an OthersError.
type ManifestAnswer struct {
	// Ticket is the one of the OthersError if its fields are to be taken over.
	Ticket string
	// Left are the fields that are left out of the object.
	Left []string
}

// FindKind finds the resource of a kind in any version that is served, not only in
// the preferred one. gvr is "" if there is none.
func (s *ResourceService) FindKind(contextName, apiVersion, kind string) (gvr string, namespaced bool, err error) {
	conn, err := s.appService.ClusterManager().GetConnection(contextName)
	if err != nil {
		return "", false, err
	}
	list, err := conn.Discovery.ServerResourcesForGroupVersion(apiVersion)
	if apierrors.IsNotFound(err) {
		return "", false, nil
	} else if err != nil {
		return "", false, fmt.Errorf("reading the kinds of %s: %w", apiVersion, err)
	}
	for _, r := range list.APIResources {
		if r.Kind == kind && !strings.Contains(r.Name, "/") {
			gvr, err = resource.GVRStringFromAPIResource(apiVersion, r.Name)
			return gvr, r.Namespaced, err
		}
	}
	return "", false, nil
}

// Settings are an object without what the cluster writes in it.
func Settings(obj map[string]any) map[string]any {
	obj = maps.Clone(obj)
	delete(obj, "status")
	if meta, ok := obj["metadata"].(map[string]any); ok {
		meta = maps.Clone(meta)
		for _, field := range []string{"managedFields", "resourceVersion", "uid", "generation", "creationTimestamp"} {
			delete(meta, field)
		}
		obj["metadata"] = meta
	}
	return obj
}

// TryCreate asks the cluster what CreateResource would make, which makes
// nothing. A field that the kind does not have is an error; so is a kind that
// cannot be tried, an *UntriedError.
func (s *ResourceService) TryCreate(contextName, gvr, namespace string, obj map[string]any) (map[string]any, error) {
	if err := s.canTry(contextName, gvr); err != nil {
		return nil, err
	}
	return s.engine.TryCreate(cluster.DryRuns(s.ctx), contextName, gvr, s.sanitizeNamespace(contextName, gvr, namespace), obj)
}

// canTry refuses a trial that might write, with an *UntriedError.
func (s *ResourceService) canTry(contextName, gvr string) error {
	kind, err := resource.ParseGVR(gvr)
	if err != nil {
		return err
	}
	return s.appService.keepsDryRuns(s.ctx, contextName, kind)
}

func namesOf(obj map[string]any) (namespace, name string) {
	namespace, _, _ = nestedString(obj, "metadata", "namespace")
	name, _, _ = nestedString(obj, "metadata", "name")
	return namespace, name
}

var ticketKey = func() []byte {
	key := make([]byte, sha256.Size)
	_, _ = rand.Read(key) // which never fails
	return key
}()

// questionOf is what the API server's refusal to apply obj over live comes to,
// nil if it is about something else. live is nil if it could not be read.
func questionOf(gvr string, live, obj map[string]any, err error) *OthersError {
	q := &OthersError{Conflicts: conflictsOf(err), err: err}
	if len(q.Conflicts) == 0 {
		return nil
	}
	// Several managers come in any order.
	slices.SortStableFunc(q.Conflicts, func(a, b FieldConflict) int { return cmp.Compare(a.Manager, b.Manager) })
	uid, _, _ := nestedString(live, "metadata", "uid")
	namespace, name := namesOf(obj)
	var all []string
	for i := range q.Conflicts {
		c := &q.Conflicts[i]
		is, becomes := fieldValue(live, "."+c.Field), fieldValue(obj, "."+c.Field)
		// It has the name that it has in the version its manager uses, such as a field of
		// autoscaling/v1. What it is in this version is unknown, so the ticket is for all.
		unknown := is == nil && becomes == nil
		if unknown {
			is, becomes = Settings(live), obj
		}
		_, named := stepsTo(obj, "."+c.Field)
		c.Unnamed = !named
		line, _ := json.Marshal([]any{c.Field, c.Manager, is, becomes})
		all = append(all, string(line))
		if c.Hidden = live == nil || gvr == gvrSecrets || unknown; !c.Hidden {
			c.From, c.To = shown(is, becomes)
		}
	}
	slices.Sort(all)
	mac := hmac.New(sha256.New, ticketKey)
	_ = json.NewEncoder(mac).Encode([]any{gvr, namespace, name, uid, all})
	q.Ticket = hex.EncodeToString(mac.Sum(nil))
	return q
}

// opened are conflicts with the values that a Secret has and would have.
func opened(conflicts []FieldConflict, live, obj map[string]any) []FieldConflict {
	out := slices.Clone(conflicts)
	for i := range out {
		c := &out[i]
		is, becomes := fieldValue(live, "."+c.Field), fieldValue(obj, "."+c.Field)
		if c.Hidden = is == nil && becomes == nil; !c.Hidden {
			c.From, c.To = shown(is, becomes)
		}
	}
	return out
}

func conflictsOf(err error) []FieldConflict {
	status, ok := err.(apierrors.APIStatus)
	if !ok || !apierrors.IsConflict(err) || status.Status().Details == nil {
		return nil
	}
	var out []FieldConflict
	for _, c := range status.Status().Details.Causes {
		if c.Type == metav1.CauseTypeFieldManagerConflict {
			who := c.Message // conflict with "kubectl" with subresource "scale" using apps/v1
			if parts := strings.Split(c.Message, `"`); len(parts) >= 3 {
				who = parts[1]
			}
			out = append(out, FieldConflict{Field: strings.TrimPrefix(c.Field, "."), Manager: who})
		}
	}
	return out
}

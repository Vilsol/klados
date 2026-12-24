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
	"io"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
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
		err = try(true)
	}
	return t, err
}

// ApplyObject applies one object, on the server side as ApplyManifest does, and
// returns it as it is then. If it would change fields that others manage, the
// error is an *OthersError, unless the answer has the ticket of just that. The fields
// that it leaves out are not in obj any more.
func (s *ResourceService) ApplyObject(contextName, gvr string, obj map[string]any, answer ManifestAnswer) (map[string]any, error) {
	return writeObject(s, contextName, applyingManifest, func(s *ResourceService, id string) (map[string]any, error) {
		stored, _, err := s.applyAgreed(id, gvr, asStored(gvr, obj), answer)
		return stored, err
	})
}

// mostChanges is how often an object may change while its fields are taken over.
const mostChanges = 5

// ErrGone is of an object that would be made without the fields that were left out.
var ErrGone = errors.New("it was deleted since klados asked, and is not made again without the fields that were left out; apply it again to make it with all of them")

// applyAgreed is ApplyObject, which also says what it did, as in ApplyResult. Of the
// answer it takes the ticket, and that fields were left out of obj.
func (s *ResourceService) applyAgreed(id, gvr string, obj map[string]any, answer ManifestAnswer) (stored map[string]any, action string, err error) {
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
				return nil, "", ErrGone
			} else if unread != nil {
				return nil, "", fmt.Errorf("klados cannot tell whether it is still there, and does not make it without the fields that were left out: %w", unread)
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
			return nil, "", q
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
			return nil, "", err
		}
		is := unstructured.Unstructured{Object: stored}
		was := unstructured.Unstructured{Object: live}
		switch {
		case apierrors.IsNotFound(unread):
			action = "created"
		case unread != nil: // it may have been there
			action = "applied"
		case is.GetResourceVersion() != "" && is.GetResourceVersion() == was.GetResourceVersion():
			action = "unchanged"
		default:
			action = "configured"
		}
		return stored, action, nil
	}
	return nil, "", err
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

const applyingManifest = "applying a manifest"

// ManifestResult is what became of the objects of a text, or what would.
type ManifestResult struct {
	// Sent is false if nothing was: it was a trial, or the user is to be asked first.
	Sent    bool          `json:"sent"`
	Objects []ApplyResult `json:"objects"`
}

// ApplyResult is that of one object. It was not applied if it has an
// OthersError.
type ApplyResult struct {
	// Object is its place in the text, from 0.
	Object    int    `json:"object"`
	GVR       string `json:"gvr"`
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Action    string `json:"action"` // "created" | "configured" | "unchanged" | "applied"
	Error     string `json:"error,omitempty"`
	// Unsure: it was sent, and the answer did not come.
	Unsure bool `json:"unsure,omitempty"`
	// Untried is why the cluster was not asked what would become of it.
	Untried string `json:"untried,omitempty"`
	*OthersError
}

// ManifestAnswer is what the user said of an object with an OthersError.
type ManifestAnswer struct {
	// Object is its place in the text, from 0.
	Object int
	// Ticket is the one of the OthersError if its fields are to be taken over.
	Ticket string
	// Left are the fields that are left out of the object.
	Left []string
	// Done: it was dealt with before, and is not sent again.
	Done bool
}

// ApplyManifest applies the objects of a text, one after another. It tries them
// first: if some would change fields that others manage, and answers does not say
// what to do, none is sent and the user is to be asked. An object that cannot be
// tried, or that others changed since, may still have an OthersError when the rest
// was sent.
func (s *ResourceService) ApplyManifest(contextName, yamlContent string, answers ...ManifestAnswer) (ManifestResult, error) {
	objects := objectsOf(yamlContent, answers)
	tried, err := writeObject(s, contextName, applyingManifest, func(s *ResourceService, id string) ([]ApplyResult, error) {
		return s.tryObjects(id, objects)
	})
	if err != nil || slices.ContainsFunc(tried, func(r ApplyResult) bool { return r.OthersError != nil }) {
		return ManifestResult{Objects: tried}, err
	}
	out := ManifestResult{Sent: true, Objects: []ApplyResult{}}
	for _, o := range objects {
		out.Objects = append(out.Objects, s.send(contextName, *o))
	}
	return out, nil
}

// TryManifest is what ApplyManifest would do, which changes nothing.
func (s *ResourceService) TryManifest(contextName, yamlContent string) (ManifestResult, error) {
	tried, err := s.tryObjects(contextName, objectsOf(yamlContent, nil))
	return ManifestResult{Objects: tried}, err
}

// manifestObject is an object of a text, with what is known of it by the text.
type manifestObject struct {
	ApplyResult
	object map[string]any
	answer ManifestAnswer
}

// objectsOf reads the objects of a text that are not done.
func objectsOf(text string, answers []ManifestAnswer) (out []*manifestObject) {
	decoder := yaml.NewDecoder(strings.NewReader(text))
	for place := 0; ; place++ {
		var doc yaml.Node
		var raw map[string]any
		err := decoder.Decode(&doc)
		if err == nil {
			asKubernetesReads(&doc)
			err = doc.Decode(&raw)
		}
		if err == io.EOF {
			return out
		}
		if err == nil && len(raw) == 0 {
			place--
			continue
		}
		var answer ManifestAnswer
		if i := slices.IndexFunc(answers, func(a ManifestAnswer) bool { return a.Object == place }); i >= 0 {
			answer = answers[i]
		}
		_, badType := err.(*yaml.TypeError)
		if !answer.Done {
			u := unstructured.Unstructured{Object: raw}
			o := &manifestObject{ApplyResult: ApplyResult{Object: place, Kind: u.GetKind(), Namespace: u.GetNamespace(), Name: u.GetName()}, object: raw, answer: answer}
			switch {
			case err != nil:
				o.Error = fmt.Sprintf("decode YAML: %v", err)
			case u.GetAPIVersion() == "" || o.Kind == "":
				o.Error = "missing apiVersion or kind"
			}
			out = append(out, o)
		}
		if err != nil && !badType {
			return out
		}
	}
}

func (s *ResourceService) kindsOf(id string) (kindResolver, error) {
	conn, err := s.appService.ClusterManager().GetConnection(id)
	if err != nil {
		return kindResolver{}, err
	}
	return kindResolver{disc: conn.Discovery, known: map[string]*metav1.APIResourceList{}}, nil
}

// find finds the kind of an object, and makes of it what is sent.
func (k kindResolver) find(o *manifestObject) error {
	gvr, namespaced, err := k.resolve((&unstructured.Unstructured{Object: o.object}).GetAPIVersion(), o.Kind)
	switch {
	case err != nil:
		return err
	case !namespaced:
		o.Namespace = ""
		unstructured.RemoveNestedField(o.object, "metadata", "namespace")
	case o.Namespace == "":
		return fmt.Errorf("%s %s has no metadata.namespace", o.Kind, o.Name)
	}
	if o.object, err = Without(gvr, o.object, o.answer.Left); err != nil {
		return err
	}
	o.GVR = gvr
	return nil
}

// triedAtOnce is how many objects of a text are tried at a time.
const triedAtOnce = 4

// tryObjects says what would become of each.
func (s *ResourceService) tryObjects(id string, objects []*manifestObject) ([]ApplyResult, error) {
	kinds, err := s.kindsOf(id)
	if err != nil {
		return nil, err
	}
	made := map[string]bool{} // the namespaces that the text has
	out := make([]ApplyResult, len(objects))
	for i, o := range objects {
		if out[i] = o.ApplyResult; o.Error != "" {
			continue
		}
		if err := kinds.find(o); err != nil {
			out[i].Error = err.Error()
		} else {
			out[i] = o.ApplyResult
		}
		made[o.Name] = made[o.Name] || o.GVR == "core.v1.namespaces"
	}
	var trials sync.WaitGroup
	slots := make(chan struct{}, triedAtOnce)
	for i, o := range objects {
		if out[i].Error == "" {
			trials.Go(func() {
				slots <- struct{}{}
				defer func() { <-slots }()
				s.try(id, o, made[o.Namespace], &out[i])
			})
		}
	}
	trials.Wait()
	return out, nil
}

func (s *ResourceService) try(id string, o *manifestObject, withNamespace bool, out *ApplyResult) {
	t, err := s.TryApply(id, o.GVR, o.object)
	untried, is := errors.AsType[*UntriedError](err)
	switch {
	case (err == nil || is) && t.Live == nil && len(o.answer.Left) > 0:
		out.Error = ErrGone.Error()
	case is:
		out.Untried = untried.Why
	case withNamespace && apierrors.IsNotFound(err):
		out.Untried = "its namespace is made with it"
	case err != nil:
		out.Error = err.Error()
	case t.Ticket != "" && t.Ticket != o.answer.Ticket:
		out.OthersError = &OthersError{Conflicts: t.Conflicts, Ticket: t.Ticket}
	case t.Live == nil:
		out.Action = "created"
	case reflect.DeepEqual(Settings(t.Live), Settings(t.Result)):
		out.Action = "unchanged"
	default:
		out.Action = "configured"
	}
}

// send is a request of its own for each object, so that it is known of each what
// became of it when the cluster goes away, or turns read-only, between them.
func (s *ResourceService) send(contextName string, o manifestObject) ApplyResult {
	if o.Error != "" {
		return o.ApplyResult
	}
	out, err := writeObject(s, contextName, applyingManifest, func(s *ResourceService, id string) (_ ApplyResult, err error) {
		o := o // it may go on after the answer
		if o.GVR == "" {
			// Its kind may be there by now, with an object before it.
			var kinds kindResolver
			if kinds, err = s.kindsOf(id); err == nil {
				err = kinds.find(&o)
			}
		}
		if err == nil {
			_, o.Action, err = s.applyAgreed(id, o.GVR, o.object, o.answer)
		}
		return o.ApplyResult, err
	})
	if out.Kind == "" {
		out = o.ApplyResult
	}
	if others, is := errors.AsType[*OthersError](err); is {
		out.OthersError = others
	} else if err != nil {
		_, out.Unsure = errors.AsType[*cluster.UncertainWriteError](err)
		out.Error = err.Error()
	}
	return out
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

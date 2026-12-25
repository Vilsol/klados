package cluster

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Vilsol/slox"
	authv1 "k8s.io/api/authorization/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/realtime"
)

// What the user may do on a cluster (RBAC and whatever else its API server
// goes by), for the buttons of both frontends. It is help and no protection:
// the API server judges each call by itself, and what is not known counts as
// allowed.
//
// The rules of a namespace (SelfSubjectRulesReview) say what is allowed with one
// request for a minute, whatever is opened in it. They prove no "no": an API
// server may not name all of them (one that asks a webhook, as EKS, GKE and AKS
// do), and names none of an authorizer that has no rules (system:masters). So what
// they do not allow is asked about by itself (SelfSubjectAccessReview): for every
// object first, then for this one, which a rule may name.
//
// Nothing is asked before somebody opens an object or a menu, or picks rows.

// Access is one thing that a user may or may not do.
type Access struct {
	Verb, GVR, Subresource string
	// Namespace is empty for a kind without namespaces, Name for objects that
	// are not known by name.
	Namespace, Name string
	// Everywhere is of a kind with namespaces, in all of them at once.
	Everywhere bool
}

// Verdict says whether a user may do something.
type Verdict int8

const (
	NotKnown Verdict = iota
	Yes
	No
)

const (
	// rightsLife is how long an answer is good for, also that there was none.
	rightsLife = time.Minute
	// maxRights bounds the answers kept for a connection. The rules of a namespace
	// may be some ten kilobytes.
	maxRights = 256
	// A review is given up after this long.
	reviewTimeout = 10 * time.Second

	namespacesGVR = "core.v1.namespaces"
)

// rightsQuestion is what is asked of the API server: about an Access or, without a
// verb, for the rules of a namespace.
type rightsQuestion Access

type rightsAnswer struct {
	at      time.Time
	verdict Verdict
	rules   PermissionSet
}

type rightsCall struct {
	done   chan struct{}
	ended  bool
	answer rightsAnswer
	// late: somebody went on without the answer, and is told when it is there.
	late bool
}

// rights is what a Connection knows of them.
type rights struct {
	mu    sync.Mutex
	known map[rightsQuestion]rightsAnswer
	calls map[rightsQuestion]*rightsCall
	// refusedAt is when a refused call last made the answers doubtful.
	refusedAt time.Time
}

// ask gives the answer to q, waiting for it until ctx ends. After that it gives
// an older one, if there is any, and late runs once the new one is there.
func (r *rights) ask(ctx context.Context, q rightsQuestion, review func() rightsAnswer, late func()) rightsAnswer {
	r.mu.Lock()
	old, have := r.known[q]
	if have && time.Since(old.at) < rightsLife {
		r.mu.Unlock()
		return old
	}
	c := r.calls[q]
	if c == nil {
		c = &rightsCall{done: make(chan struct{})}
		if r.calls == nil {
			r.calls = map[rightsQuestion]*rightsCall{}
		}
		r.calls[q] = c
		go func() {
			// The zero answer knows nothing, which allows the user to try.
			answer, _ := caught.Do(ctx, "asking what the user may do", func() (rightsAnswer, error) { return review(), nil })
			answer.at = time.Now()
			r.mu.Lock()
			c.answer, c.ended = answer, true
			// After forget it may be of the time before.
			if r.calls[q] == c {
				delete(r.calls, q)
				r.keep(q, answer)
			}
			tell := c.late
			r.mu.Unlock()
			close(c.done)
			if tell {
				late()
			}
		}()
	}
	r.mu.Unlock()

	select {
	case <-c.done:
	case <-ctx.Done():
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if c.ended {
		return c.answer
	}
	c.late = true
	return old
}

func (r *rights) keep(q rightsQuestion, a rightsAnswer) {
	if r.known == nil {
		r.known = map[rightsQuestion]rightsAnswer{}
	}
	if _, ok := r.known[q]; !ok && len(r.known) >= maxRights {
		var oldest rightsQuestion
		at := time.Now()
		for k, v := range r.known {
			if v.at.Before(at) {
				oldest, at = k, v.at
			}
		}
		delete(r.known, oldest)
	}
	r.known[q] = a
}

func (r *rights) learn(q rightsQuestion, a rightsAnswer) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.keep(q, a)
}

// forget has everything asked anew; false if nothing was asked yet.
func (r *rights) forget() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	some := len(r.known)+len(r.calls) > 0
	r.known, r.calls = nil, nil
	return some
}

// refused is forget after the API server refused something. Many may be
// refused at once, which tells no more than one.
func (r *rights) refused() bool {
	r.mu.Lock()
	again := time.Since(r.refusedAt) >= accessRecheck
	if again {
		r.refusedAt = time.Now()
	}
	r.mu.Unlock()
	return again && r.forget()
}

// May says whether the user may do a, as the API server answers until ctx ends.
// What comes later is told by the topic cluster:<id>:permissions.
func (m *Manager) May(ctx context.Context, contextRef string, a Access) Verdict {
	conn, err := m.GetConnection(contextRef)
	if err != nil || conn.link == nil || conn.link.refusing() != nil {
		return NotKnown
	}
	gv, err := realtime.ParseGVR(a.GVR)
	if err != nil {
		return NotKnown
	}
	creates := a.Verb == "create" && a.Subresource == ""
	if creates {
		a.Name = "" // the API server is asked before it knows the name
	}
	rulesOf := a.Namespace
	switch {
	case a.Everywhere:
		a.Namespace, rulesOf = "", rulesNamespace
	case a.GVR == namespacesGVR && a.Name != "":
		// A request for a namespace is one in it.
		a.Namespace, rulesOf = a.Name, a.Name
	case a.GVR == namespacesGVR || m.ClusterScoped(contextRef, a.GVR):
		// The rules of any namespace have those of the cluster, and klados has
		// these already. What a Role there says of such a kind means nothing, so
		// a "yes" may be wrong, and a "no" not.
		a.Namespace, rulesOf = "", rulesNamespace
	case a.Namespace == "":
		return NotKnown // anywhere: some namespace may allow it
	}

	ask := func(q rightsQuestion, review func(ctx context.Context) rightsAnswer) rightsAnswer {
		return conn.rights.ask(ctx, q, func() rightsAnswer {
			parent := conn.connCtx
			if parent == nil {
				parent = context.WithoutCancel(ctx) // built by a test
			}
			ctx, cancel := context.WithTimeout(ReadsOnly(FailFast(parent)), reviewTimeout)
			defer cancel()
			return review(ctx)
		}, func() { m.rightsChanged(conn.ID) })
	}
	rules := ask(rightsQuestion{Namespace: rulesOf}, func(ctx context.Context) rightsAnswer {
		return rightsAnswer{rules: FetchPermissions(ctx, conn.Clientset, rulesOf)}
	})
	if rules.at.IsZero() {
		return NotKnown
	}
	if v := rules.rules.verdict(gv, a); v != No {
		return v
	}

	access := func(a Access) Verdict {
		return ask(rightsQuestion(a), func(ctx context.Context) rightsAnswer {
			allowed, err := conn.reviewAccess(ctx, &authv1.ResourceAttributes{
				Namespace: a.Namespace, Verb: a.Verb, Group: gv.Group, Version: gv.Version, Resource: gv.Resource, Subresource: a.Subresource, Name: a.Name,
			})
			switch {
			case err != nil:
				slox.Debug(ctx, "access review failed", "error", err)
				return rightsAnswer{}
			case allowed:
				return rightsAnswer{verdict: Yes}
			}
			return rightsAnswer{verdict: No}
		}).verdict
	}
	all := a
	all.Name = ""
	v := access(all)
	switch {
	case v != No || creates || a.Everywhere, !rules.rules.Incomplete && !rules.rules.Inferred:
		return v // no rule names an object
	case a.Name == "":
		return NotKnown // it may be allowed by name
	}
	return access(a)
}

// MayNow is May without waiting. It gives an answer that is due to be asked for
// again until the new one is there.
func (m *Manager) MayNow(contextRef string, a Access) Verdict {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return m.May(ctx, contextRef, a)
}

// rightsChanged tells that what May says may be another.
func (m *Manager) rightsChanged(id ContextID) { m.emitTopic(id, "cluster:%s:permissions", nil) }

// verdict is what the rules say of a, as RBAC reads them. No is a proof only if
// they are complete.
func (p PermissionSet) verdict(gvr schema.GroupVersionResource, a Access) Verdict {
	resource := gvr.Resource
	if a.Subresource != "" {
		resource += "/" + a.Subresource
	}
	v := No
	for _, r := range p.Rules {
		has := func(list []string, want string) bool {
			return slices.Contains(list, "*") || slices.Contains(list, want)
		}
		if !has(r.Verbs, a.Verb) || !has(r.APIGroups, gvr.Group) || !has(r.Resources, resource) && (a.Subresource == "" || !slices.Contains(r.Resources, "*/"+a.Subresource)) {
			continue
		}
		switch {
		case len(r.ResourceNames) == 0, a.Name != "" && slices.Contains(r.ResourceNames, a.Name):
			return Yes
		case a.Name == "" && (a.Verb != "create" || a.Subresource != ""):
			v = NotKnown // some of them
		}
	}
	return v
}

// isReview: the request asks what the user may do. It is a POST, and changes
// nothing. base is the path of the API server's own address, so that nothing
// that passes through the API server is taken for one.
func isReview(req *http.Request, base string) bool {
	rest, ok := strings.CutPrefix(req.URL.EscapedPath(), base+"/apis/authorization.k8s.io/v1/")
	return ok && req.Method == http.MethodPost && (rest == "selfsubjectaccessreviews" || rest == "selfsubjectrulesreviews")
}

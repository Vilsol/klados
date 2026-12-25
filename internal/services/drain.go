package services

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptrace"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/sasha-s/go-deadlock"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	policyv1beta1 "k8s.io/api/policy/v1beta1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	utilerrors "k8s.io/apimachinery/pkg/util/errors"
	"k8s.io/client-go/kubernetes"
	policyv1client "k8s.io/client-go/kubernetes/typed/policy/v1"
	policyv1beta1client "k8s.io/client-go/kubernetes/typed/policy/v1beta1"
	"k8s.io/client-go/rest"
	"k8s.io/kubectl/pkg/drain"

	"github.com/Vilsol/klados/internal/caught"
	"github.com/Vilsol/klados/internal/cluster"
)

// DrainOutcome is how a drain ended; empty while it runs.
type DrainOutcome string

const (
	// DrainSucceeded: every pod the drain had to evict left the node.
	DrainSucceeded DrainOutcome = "succeeded"
	// DrainFailed: the drain gave up; DrainResult.Message says why.
	DrainFailed DrainOutcome = "failed"
	// DrainCancelled: the user cancelled it.
	DrainCancelled DrainOutcome = "cancelled"
	// DrainReadOnly: its cluster became read-only.
	DrainReadOnly DrainOutcome = "read-only"
	// DrainDisconnected: the connection it ran on was closed.
	DrainDisconnected DrainOutcome = "disconnected"
)

// DrainPodLeft is a pod that a drain had to evict and that did not leave, or
// not that the drain knows, and why.
type DrainPodLeft struct {
	Namespace, Name, Reason string
}

// DrainResult is how a drain ended, for the user.
type DrainResult struct {
	Outcome DrainOutcome
	Message string
	// PodsLeft of a drain that runs are those whose eviction was refused so far.
	PodsLeft []DrainPodLeft
}

// DrainReport is the last drain of a node: what it logged, and its result
// once it ended.
type DrainReport struct {
	Active bool
	DrainOptions
	// Pods are those to evict, Gone those of them that left; 0 until it is known.
	Pods, Gone int
	Log        []string
	// Dropped counts the oldest lines that Log no longer has.
	Dropped int
	DrainResult
}

// DrainOptions are what the user chose.
type DrainOptions struct {
	// KeepEmptyDir leaves the pods that have data in an emptyDir volume on the
	// node: evicting one deletes it.
	KeepEmptyDir bool
	// UID is the node that the user saw, "" for whichever has the name.
	UID string
}

// DrainPlan is what a drain would do, as far as the pods of now tell.
type DrainPlan struct {
	// Evict are the pods that would have to leave, with EmptyDir among them:
	// those whose emptyDir data would be deleted.
	Evict, EmptyDir []DrainPod
	// Refuses is why it would stop before it evicts any, Refused for which pods.
	Refuses string
	Refused []DrainPodLeft
}

// DrainPod names a pod.
type DrainPod struct {
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
}

// DrainEnded is the payload of drain:ended, which every window hears.
type DrainEnded struct {
	Context string       `json:"context"`
	Node    string       `json:"node"`
	Outcome DrainOutcome `json:"outcome"`
	Message string       `json:"message"`
}

const (
	// maxDrainLog bounds the text kept of one drain's log, in bytes.
	maxDrainLog = 256 << 10
	// maxEndedDrains is how many ended drains are kept.
	maxEndedDrains = 20
	// drainTimeout is how long the pods of a node may take to leave, outages
	// not counted.
	drainTimeout = 5 * time.Minute
	// evictionRetryDelay is kubectl's.
	evictionRetryDelay = 5 * time.Second
	drainPollInterval  = 500 * time.Millisecond
)

// drainStop is the cause a drain's context is cancelled with.
type drainStop struct {
	outcome DrainOutcome
	reason  string
}

func (e drainStop) Error() string { return e.reason }

// DrainSession is the last drain of a node, running or ended.
type DrainSession struct {
	contextName string
	nodeName    string
	cancel      context.CancelCauseFunc
	opts        DrainOptions
	pods, gone  int
	log         []string
	logBytes    int
	dropped     int
	// guard knows the evictions, nil until the drain begins.
	guard *drainGuard
	// result is nil while the drain runs.
	result *DrainResult
}

type DrainService struct {
	appService *AppService
	sessions   map[string]*DrainSession
	// ended lists the sessions with a result, oldest first.
	ended    []*DrainSession
	mu       deadlock.Mutex
	ctx      context.Context
	onChange []func(contextName, nodeName string)
	onReport []func(contextName, nodeName string)
	timeout  time.Duration
}

// OnReport registers fn to run when a drain has more to report, in the way of
// OnChange.
func (s *DrainService) OnReport(fn func(contextName, nodeName string)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onReport = append(s.onReport, fn)
}

// reported says that the report of a node's drain changed.
func (s *DrainService) reported(contextName, nodeName string) {
	s.emit(contextName, ":"+nodeName, nil)
	s.mu.Lock()
	hooks := slices.Clone(s.onReport)
	s.mu.Unlock()
	for _, fn := range hooks {
		fn(contextName, nodeName)
	}
}

// OnChange registers fn to run after a node's drain state (IsActive) changes.
// It runs on the goroutine that changed it, outside the service's lock.
func (s *DrainService) OnChange(fn func(contextName, nodeName string)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onChange = append(s.onChange, fn)
}

func (s *DrainService) changed(contextName, nodeName string) {
	s.mu.Lock()
	hooks := slices.Clone(s.onChange)
	s.mu.Unlock()
	for _, fn := range hooks {
		fn(contextName, nodeName)
	}
}

func NewDrainService(appSvc *AppService) *DrainService {
	return &DrainService{
		appService: appSvc,
		sessions:   make(map[string]*DrainSession),
		timeout:    drainTimeout,
	}
}

func (s *DrainService) Startup(ctx context.Context) error {
	s.ctx = ctx
	return nil
}

func (s *DrainService) Shutdown() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sess := range s.sessions {
		sess.cancel(nil)
	}
	return nil
}

func sessionKey(contextName, nodeName string) string {
	return contextName + ":" + nodeName
}

// emit publishes drain:{ctx}{suffix} under the context's id.
func (s *DrainService) emit(contextName, suffix string, data any) {
	s.appService.emitContext(contextName, "drain:", suffix, data)
}

func (s *DrainService) updated(contextName string) {
	s.emit(contextName, ":updated", nil)
}

func (s *DrainService) StartDrain(contextName, nodeName string) error {
	return s.appService.Serve(s.ctx, cluster.Request{Context: contextName, Write: "draining a node"}, func(_ context.Context, id string) error {
		return s.start(id, nodeName, DrainOptions{})
	})
}

func (s *DrainService) start(contextName, nodeName string, opts DrainOptions) error {
	key := sessionKey(contextName, nodeName)
	s.mu.Lock()
	prev := s.sessions[key]
	if prev != nil && prev.result == nil {
		s.mu.Unlock()
		return fmt.Errorf("drain already active for node %s", nodeName)
	}
	// drainGuard asks again for each eviction.
	ctx, cancel := context.WithCancelCause(cluster.Writing(cluster.ThroughOutages(s.ctx), nil))
	sess := &DrainSession{contextName: contextName, nodeName: nodeName, opts: opts, cancel: cancel}
	s.sessions[key] = sess
	s.ended = slices.DeleteFunc(s.ended, func(e *DrainSession) bool { return e == prev })
	s.mu.Unlock()

	s.changed(contextName, nodeName)
	s.updated(contextName)

	go func() {
		result, err := caught.Do(ctx, "draining a node", func() (DrainResult, error) { return s.drain(ctx, sess), nil })
		if err != nil {
			result = DrainResult{Outcome: DrainFailed, Message: err.Error()}
		}
		cancel(nil)
		s.end(sess, result)
	}()
	return nil
}

func (s *DrainService) end(sess *DrainSession, result DrainResult) {
	s.mu.Lock()
	sess.result = &result
	s.ended = append(s.ended, sess)
	if len(s.ended) > maxEndedDrains {
		old := s.ended[0]
		s.ended = slices.Delete(s.ended, 0, 1)
		delete(s.sessions, sessionKey(old.contextName, old.nodeName))
	}
	s.mu.Unlock()

	s.changed(sess.contextName, sess.nodeName)
	s.updated(sess.contextName)
	s.reported(sess.contextName, sess.nodeName)
	s.appService.Emit("drain:ended", DrainEnded{Context: sess.contextName, Node: sess.nodeName, Outcome: result.Outcome, Message: result.Message})
}

// log keeps a line and says that the drain's report changed.
func (s *DrainService) log(sess *DrainSession, line string) {
	s.mu.Lock()
	sess.log = append(sess.log, line)
	sess.logBytes += len(line)
	for sess.logBytes > maxDrainLog && len(sess.log) > 1 {
		sess.logBytes -= len(sess.log[0])
		sess.log = sess.log[1:]
		sess.dropped++
	}
	s.mu.Unlock()
	s.reported(sess.contextName, sess.nodeName)
}

// count notes how many pods have to leave, or that one more did.
func (s *DrainService) count(sess *DrainSession, pods, gone int) {
	s.mu.Lock()
	sess.pods += pods
	sess.gone += gone
	s.mu.Unlock()
	s.reported(sess.contextName, sess.nodeName)
}

// Report returns the last drain of a node; false when none is known.
func (s *DrainService) Report(contextName, nodeName string) (DrainReport, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessions[sessionKey(contextName, nodeName)]
	if !ok {
		return DrainReport{}, false
	}
	r := DrainReport{Active: sess.result == nil, DrainOptions: sess.opts, Pods: sess.pods, Gone: sess.gone, Log: slices.Clone(sess.log), Dropped: sess.dropped}
	if sess.result != nil {
		r.DrainResult = *sess.result
	} else if sess.guard != nil {
		r.PodsLeft = sess.guard.held()
	}
	return r, true
}

// drain cordons the session's node, evicts its pods and waits for them to
// go. It ends at once when ctx does, and says how it ended.
func (s *DrainService) drain(ctx context.Context, sess *DrainSession) DrainResult {
	contextName, nodeName := sess.contextName, sess.nodeName
	log := func(msg string) { s.log(sess, msg) }
	mgr := s.appService.ClusterManager()
	conn, err := mgr.GetConnection(contextName)
	if err != nil {
		return DrainResult{Outcome: DrainFailed, Message: sentence(err.Error()) + " Nothing was evicted."}
	}
	disconnected := drainStop{DrainDisconnected, fmt.Sprintf("the connection to %q was closed", mgr.DisplayName(contextName))}
	if c := conn.Context(); c != nil {
		defer context.AfterFunc(c, func() { sess.cancel(disconnected) })()
	}

	// Read-only turned on (settings, the header, or a kubeconfig reload)
	// stops the drain: checked as each eviction is about to be sent, and
	// every drainPollInterval while it waits. kubectl sends every pod's
	// eviction at once, so what a stop prevents is an eviction not sent
	// yet, in practice the retry of one a disruption budget refused.
	guard := &drainGuard{check: func() error {
		if !s.appService.ReadOnly(contextName) {
			return nil
		}
		return s.appService.readOnlyError(contextName, "draining")
	}, cancel: sess.cancel, log: log, accepted: map[string]bool{}, refused: map[string]string{}, sent: map[string]bool{}}
	s.mu.Lock()
	sess.guard = guard
	s.mu.Unlock()
	go guard.poll(ctx, conn.Usable, s.timeout)

	// One list of the node's pods, bounded as a whole: the result must come
	// quickly when the API server is slow, and at once when it is gone.
	listNode := func() ([]corev1.Pod, error) {
		rctx, done := context.WithTimeout(cluster.FailFast(s.ctx), 5*time.Second)
		defer done()
		list, err := conn.Clientset.CoreV1().Pods("").List(rctx, metav1.ListOptions{FieldSelector: "spec.nodeName=" + nodeName})
		if err != nil {
			return nil, err
		}
		return list.Items, nil
	}
	// failed is the result of a drain that err ended, or what cancelled ctx.
	// cordon says what is known of the node's.
	failed := func(err error, cordon string, pods []corev1.Pod) DrainResult {
		stop, stopped := errors.AsType[drainStop](context.Cause(ctx))
		// A closed connection refuses calls a moment before its context ends.
		if now, gone := mgr.GetConnection(contextName); !stopped && (gone != nil || now != conn) {
			stop, stopped = disconnected, true
		}
		switch {
		case stopped:
			err = stop
		case ctx.Err() != nil:
			stop = drainStop{DrainCancelled, "klados is closing"}
			err = stop
		default:
			stop.outcome = DrainFailed
			log("ERROR: " + err.Error())
		}
		return guard.result(stop.outcome, err, cordon, pods, listNode)
	}

	node, err := conn.Clientset.CoreV1().Nodes().Get(ctx, nodeName, metav1.GetOptions{})
	if err != nil {
		return failed(err, "", nil)
	}
	if sess.opts.UID != "" && string(node.UID) != sess.opts.UID {
		return failed(fmt.Errorf("node %s is another one than you saw", nodeName), "", nil)
	}
	writer := &drainWriter{emit: log}
	helper := drainHelper(ctx, drainClient{Interface: conn.Clientset, guard: guard}, sess.opts)
	// No Timeout: it would run on during an outage. guard.poll keeps it.
	helper.Out, helper.ErrOut = writer, writer
	helper.OnPodDeletionOrEvictionStarted = func(pod *corev1.Pod, evicting bool) {
		if !evicting {
			guard.accept(podKey(pod))
		}
		guard.stopIfRefused()
	}
	helper.OnPodDeletionOrEvictionFinished = func(pod *corev1.Pod, _ bool, err error) {
		if err == nil {
			guard.evicted(podKey(pod))
			s.count(sess, 0, 1)
		}
	}

	if guard.stopIfRefused() {
		return failed(ctx.Err(), "", nil)
	}
	var sent atomic.Bool
	cordon := *helper
	cordon.Ctx = whenSent(ctx, func() { sent.Store(true) })
	if err := drain.RunCordonOrUncordon(&cordon, node, true); err != nil {
		if sent.Load() && !answered(err) {
			return failed(err, "The node may be cordoned.", nil)
		}
		return failed(err, "", nil)
	}
	const cordoned = "The node stays cordoned."

	// drain.RunNodeDrain, with the pod list kept for the result.
	list, errs := helper.GetPodsForDeletion(nodeName)
	if errs != nil {
		return failed(utilerrors.NewAggregate(errs), cordoned, nil)
	}
	if warnings := list.Warnings(); warnings != "" {
		_, _ = fmt.Fprintf(writer, "WARNING: %s\n", warnings)
	}
	pods := list.Pods()
	guard.expect(pods)
	s.count(sess, len(pods), 0)
	if err := helper.DeleteOrEvictPods(pods); err != nil {
		return failed(err, cordoned, pods)
	}
	return succeeded(len(pods))
}

// drainHelper is kubectl's, with what klados asks of it.
func drainHelper(ctx context.Context, client kubernetes.Interface, opts DrainOptions) *drain.Helper {
	h := &drain.Helper{Ctx: ctx, Client: client, IgnoreAllDaemonSets: true, DeleteEmptyDirData: true, GracePeriodSeconds: -1, EvictErrorRetryDelay: evictionRetryDelay}
	if opts.KeepEmptyDir {
		h.AdditionalFilters = []drain.PodFilter{func(pod corev1.Pod) drain.PodDeleteStatus {
			if losesData(&pod) {
				return drain.MakePodDeleteStatusSkip()
			}
			return drain.MakePodDeleteStatusOkay()
		}}
	}
	return h
}

// losesData tells whether an eviction deletes data that the pod may still use.
func losesData(pod *corev1.Pod) bool {
	return pod.Status.Phase != corev1.PodSucceeded && pod.Status.Phase != corev1.PodFailed &&
		slices.ContainsFunc(pod.Spec.Volumes, func(v corev1.Volume) bool { return v.EmptyDir != nil })
}

// Plan lists the pods of a node as a drain would. It changes nothing.
func (s *DrainService) Plan(ctx context.Context, contextName, nodeName string) (DrainPlan, error) {
	conn, err := s.appService.ClusterManager().GetConnection(contextName)
	if err != nil {
		return DrainPlan{}, err
	}
	list, errs := drainHelper(ctx, conn.Clientset, DrainOptions{}).GetPodsForDeletion(nodeName)
	if list == nil {
		return DrainPlan{}, utilerrors.NewAggregate(errs)
	}
	plan := DrainPlan{}
	if len(errs) > 0 {
		plan.Refuses = sentence(utilerrors.NewAggregate(errs).Error())
		plan.Refused = refusedPods(errs)
	}
	for _, p := range list.Pods() {
		at := DrainPod{p.Namespace, p.Name}
		if plan.Evict = append(plan.Evict, at); losesData(&p) {
			plan.EmptyDir = append(plan.EmptyDir, at)
		}
	}
	return plan, nil
}

// refusedPods has a line for each pod of what kubectl says of all that have one reason:
// "cannot delete <reason>: ns/a, ns/b".
func refusedPods(errs []error) (out []DrainPodLeft) {
	for _, err := range errs {
		text := err.Error()
		at := strings.LastIndex(text, ": ") // no name of a pod has one
		if at < 0 {
			continue
		}
		why := sentence(text[:at])
		if strings.Contains(why, "no controller") {
			why = "It has no controller: nothing would start it again on another node."
		}
		for pod := range strings.SplitSeq(text[at+2:], ", ") {
			ns, name, _ := strings.Cut(pod, "/")
			out = append(out, DrainPodLeft{ns, name, why})
		}
	}
	slices.SortFunc(out, byPod)
	return out
}

func byPod(a, b DrainPodLeft) int {
	return cmp.Or(cmp.Compare(a.Namespace, b.Namespace), cmp.Compare(a.Name, b.Name))
}

func succeeded(pods int) DrainResult {
	return DrainResult{Outcome: DrainSucceeded, Message: fmt.Sprintf("Every pod to evict left the node (%d). The node stays cordoned.", pods)}
}

func podKey(p *corev1.Pod) string { return p.Namespace + "/" + p.Name }

// sentence makes an error's text one, without kubectl's advice on its flags.
func sentence(msg string) string {
	msg = strings.TrimSuffix(strings.ReplaceAll(msg, " (use --force to override)", ""), ".") + "."
	return strings.ToUpper(msg[:1]) + msg[1:]
}

// drainGuard stops a drain once its cluster is read-only or its time is up,
// and keeps what became of each pod: the evictions the API server accepted,
// refused or did not answer, and the pods kubectl saw gone.
type drainGuard struct {
	check  func() error
	cancel context.CancelCauseFunc
	log    func(string)

	mu       deadlock.Mutex
	done     []string
	accepted map[string]bool
	// refused is why a pod's last eviction was not accepted.
	refused map[string]string
	// sent are the pods whose last eviction went out and got no answer.
	sent map[string]bool
	// uids are the pods the drain set out to evict.
	uids map[string]types.UID
}

// poll stops the drain for read-only and for its timeout, and tells about
// outages. The time of an outage does not count: usable says why calls wait.
func (g *drainGuard) poll(ctx context.Context, usable func() error, left time.Duration) {
	limit, waiting := left, false
	tick := time.NewTicker(drainPollInterval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		if g.stopIfRefused() {
			return
		}
		err := usable()
		if down, ok := cluster.Unavailable(err); ok {
			if !waiting {
				g.log(fmt.Sprintf("Waiting. %s The drain goes on when the cluster answers again.", sentence(down.Error())))
			}
			waiting = true
			continue
		}
		if waiting && err == nil {
			g.log("The cluster answers again, the drain goes on.")
			waiting = false
		}
		if left -= drainPollInterval; left <= 0 {
			g.cancel(drainStop{DrainFailed, fmt.Sprintf("the pods did not leave within %s", limit)})
			return
		}
	}
}

// stopIfRefused cancels the drain when the cluster is read-only now.
func (g *drainGuard) stopIfRefused() bool {
	err := g.check()
	if err == nil {
		return false
	}
	g.cancel(drainStop{DrainReadOnly, err.Error()})
	return true
}

func (g *drainGuard) expect(pods []corev1.Pod) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.uids = map[string]types.UID{}
	for i := range pods {
		g.uids[podKey(&pods[i])] = pods[i].UID
	}
}

func (g *drainGuard) evicted(pod string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.done = append(g.done, pod)
}

func (g *drainGuard) accept(pod string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.accepted[pod] = true
	delete(g.refused, pod)
}

// maybe notes whether a pod may have been evicted without klados knowing.
func (g *drainGuard) maybe(pod string, evicted bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.sent[pod] = evicted
}

func (g *drainGuard) refuse(pod, why string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.refused[pod] = why
}

// held are the pods whose last eviction was refused, and why.
func (g *drainGuard) held() (out []DrainPodLeft) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for key, why := range g.refused {
		if why != "" {
			ns, name, _ := strings.Cut(key, "/")
			out = append(out, DrainPodLeft{ns, name, "Not evicted: " + why})
		}
	}
	slices.SortFunc(out, byPod)
	return out
}

// result says how the drain ended and which pods are left. pods are those it
// had to evict, nil when it ended before sending an eviction.
func (g *drainGuard) result(outcome DrainOutcome, cause error, cordon string, pods []corev1.Pod, listNode func() ([]corev1.Pod, error)) DrainResult {
	var agg utilerrors.Aggregate
	message := sentence(cause.Error())
	if pods == nil {
		return DrainResult{Outcome: outcome, Message: strings.TrimSpace(message + " Nothing was evicted. " + cordon)}
	}
	left, unread := g.podsLeft(pods, listNode)
	if len(left) == 0 && outcome == DrainFailed {
		return succeeded(len(pods))
	}
	if errors.As(cause, &agg) {
		// One error per pod: PodsLeft has them.
		message = ""
	}
	if unread != nil {
		message += fmt.Sprintf(" Up to %d of %d pods are still on the node, which could not be read (%s).", len(left), len(pods), unread)
	} else {
		message += fmt.Sprintf(" %d of %d pods are still on the node.", len(left), len(pods))
	}
	return DrainResult{Outcome: outcome, Message: strings.TrimSpace(message + " " + cordon), PodsLeft: left}
}

// podsLeft says which pods did not leave and why. A pod is gone when kubectl
// saw it go, when it is no longer on the node, or when another pod has its
// name now. listNode reads the node's pods as they are now, once; when that
// fails the error is returned, and pods the drain knows nothing about are
// among those left.
func (g *drainGuard) podsLeft(pods []corev1.Pod, listNode func() ([]corev1.Pod, error)) ([]DrainPodLeft, error) {
	current, listErr := listNode()
	now := map[string]corev1.Pod{}
	for _, p := range current {
		now[podKey(&p)] = p
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	var left []DrainPodLeft
	for _, p := range pods {
		key := podKey(&p)
		cur, there := now[key]
		if slices.Contains(g.done, key) || listErr == nil && (!there || cur.UID != p.UID) {
			continue
		}
		var why string
		switch refusal := g.refused[key]; {
		case g.accepted[key], cur.DeletionTimestamp != nil:
			why = "Evicted, still terminating"
			if len(cur.Finalizers) > 0 {
				why += "; finalizers: " + strings.Join(cur.Finalizers, ", ")
			}
		case g.sent[key]:
			why = "May have been evicted: the eviction was sent, and its answer did not arrive"
		case refusal != "":
			why = "Not evicted: " + refusal
		case listErr != nil:
			why = "Not known: the node's pods could not be read"
		default:
			why = "Not evicted: the drain ended first"
		}
		left = append(left, DrainPodLeft{p.Namespace, p.Name, why})
	}
	return left, listErr
}

// evict sends a pod's eviction until the API server accepts it, or refuses it
// for good. One that a disruption budget holds back is sent again after
// evictionRetryDelay, as kubectl does; kubectl's own wait could not be
// interrupted. After one that got no answer the pod says whether it has to be
// sent again. send names the pod's UID, so a repeated eviction cannot hit a
// pod that took the name meanwhile.
func (g *drainGuard) evict(ctx context.Context, client kubernetes.Interface, ns, name string, send func(context.Context, *metav1.Preconditions) error) error {
	key := ns + "/" + name
	g.mu.Lock()
	uid := g.uids[key]
	g.mu.Unlock()
	told := ""
	// noLonger is for a pod of which the log says that it waits.
	noLonger := func(now string) {
		if told != "" {
			g.log(key + " is " + now + " now.")
		}
	}
	accepted := func() error {
		g.accept(key)
		noLonger("evicted")
		return nil
	}
	gone := func() error {
		g.refuse(key, "")
		noLonger("gone")
		return apierrors.NewNotFound(corev1.Resource("pods"), name)
	}
	for {
		err := send(whenSent(ctx, func() { g.maybe(key, true) }), &metav1.Preconditions{UID: &uid})
		if err == nil {
			return accepted()
		}
		if answered(err) {
			g.maybe(key, false)
		}
		lost := unanswered(ctx, err)
		if lost || apierrors.IsConflict(err) {
			switch p, getErr := readPod(ctx, client, ns, name); {
			case apierrors.IsNotFound(getErr), getErr == nil && p.UID != uid:
				return gone()
			case getErr == nil && p.DeletionTimestamp != nil:
				return accepted()
			}
		}
		if ctx.Err() != nil {
			return err
		}
		if apierrors.IsNotFound(err) {
			return gone()
		}
		why := refusalText(err)
		g.refuse(key, why)
		if !apierrors.IsTooManyRequests(err) && !lost {
			g.log(key + " is not evicted: " + why)
			return err
		}
		if why != told {
			g.log(fmt.Sprintf("%s is not evicted yet, trying again every %s: %s", key, evictionRetryDelay, why))
			told = why
		}
		if !sleep(ctx, evictionRetryDelay) || g.stopIfRefused() {
			return ctx.Err()
		}
	}
}

// readPod reads a pod until there is an answer.
func readPod(ctx context.Context, client kubernetes.Interface, ns, name string) (*corev1.Pod, error) {
	for {
		p, err := client.CoreV1().Pods(ns).Get(ctx, name, metav1.GetOptions{})
		if err == nil || !unanswered(ctx, err) || !sleep(ctx, time.Second) {
			return p, err
		}
	}
}

// refusalText is an API error with its details: for a disruption budget they
// name it and say how many healthy pods it needs.
func refusalText(err error) string {
	text := err.Error()
	if status, ok := errors.AsType[*apierrors.StatusError](err); ok && status.ErrStatus.Details != nil {
		for _, c := range status.ErrStatus.Details.Causes {
			if c.Message != "" && !strings.Contains(text, c.Message) {
				text += " " + c.Message
			}
		}
	}
	return text
}

// whenSent is the context of a write that calls fn as soon as the write has a
// connection to go out on. If it fails later without an answer, it may have
// taken effect.
func whenSent(ctx context.Context, fn func()) context.Context {
	return httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { fn() }})
}

// answered reports whether err is the API server's answer to a call, and not
// a failure on the way there or back, a gateway's included.
func answered(err error) bool {
	status, ok := errors.AsType[*apierrors.StatusError](err)
	return ok && status.ErrStatus.Code != http.StatusBadGateway && status.ErrStatus.Code != http.StatusGatewayTimeout
}

// unanswered reports whether a call failed on its way, so that it can be made
// again: the outage it met may not be known yet, and then the gate lets calls
// through (cluster.ThroughOutages holds back only later ones).
func unanswered(ctx context.Context, err error) bool {
	_, gaveUp := cluster.Unavailable(err)
	return !answered(err) && !gaveUp && ctx.Err() == nil
}

// sleep waits for d; false when ctx ended first.
func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// drainClient is the client kubectl's drain works with: evictions go through
// guard.evict.
type drainClient struct {
	kubernetes.Interface
	guard *drainGuard
}

func (c drainClient) PolicyV1() policyv1client.PolicyV1Interface {
	return drainPolicyV1{c.Interface.PolicyV1(), c}
}

func (c drainClient) PolicyV1beta1() policyv1beta1client.PolicyV1beta1Interface {
	return drainPolicyV1beta1{c.Interface.PolicyV1beta1(), c}
}

type drainPolicyV1 struct {
	policyv1client.PolicyV1Interface
	client drainClient
}

func (p drainPolicyV1) Evictions(ns string) policyv1client.EvictionInterface {
	return drainEvictionsV1{p.PolicyV1Interface.Evictions(ns), p.RESTClient(), ns, p.client}
}

type drainEvictionsV1 struct {
	policyv1client.EvictionInterface
	rest   rest.Interface
	ns     string
	client drainClient
}

func (e drainEvictionsV1) Evict(ctx context.Context, eviction *policyv1.Eviction) error {
	return e.client.guard.evict(ctx, e.client, e.ns, eviction.Name, func(ctx context.Context, only *metav1.Preconditions) error {
		eviction.DeleteOptions.Preconditions = only
		if client, ok := e.rest.(*rest.RESTClient); ok && client != nil {
			// As Evict sends it, but once. While nobody has worked out a new
			// budget, the API server names a time to come back, and client-go
			// would wait for that ten times over without a word.
			return client.Post().AbsPath("/api/v1").Namespace(e.ns).Resource("pods").Name(eviction.Name).SubResource("eviction").
				Body(eviction).MaxRetries(0).Do(ctx).Error()
		}
		return e.EvictionInterface.Evict(ctx, eviction)
	})
}

type drainPolicyV1beta1 struct {
	policyv1beta1client.PolicyV1beta1Interface
	client drainClient
}

func (p drainPolicyV1beta1) Evictions(ns string) policyv1beta1client.EvictionInterface {
	return drainEvictionsV1beta1{p.PolicyV1beta1Interface.Evictions(ns), ns, p.client}
}

type drainEvictionsV1beta1 struct {
	policyv1beta1client.EvictionInterface
	ns     string
	client drainClient
}

func (e drainEvictionsV1beta1) Evict(ctx context.Context, eviction *policyv1beta1.Eviction) error {
	return e.client.guard.evict(ctx, e.client, e.ns, eviction.Name, func(ctx context.Context, only *metav1.Preconditions) error {
		eviction.DeleteOptions.Preconditions = only
		return e.EvictionInterface.Evict(ctx, eviction)
	})
}

func (s *DrainService) CancelDrain(contextName, nodeName string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := sessionKey(contextName, nodeName)
	sess, exists := s.sessions[key]
	if !exists || sess.result != nil {
		return fmt.Errorf("no active drain for node %s", nodeName)
	}
	sess.cancel(drainStop{DrainCancelled, "the drain was cancelled"})
	return nil
}

func (s *DrainService) IsActive(contextName, nodeName string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, exists := s.sessions[sessionKey(contextName, nodeName)]
	return exists && sess.result == nil
}

func (s *DrainService) ListActive(contextName string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var result []string
	for _, sess := range s.sessions {
		if sess.contextName == contextName && sess.result == nil {
			result = append(result, sess.nodeName)
		}
	}
	return result
}

type drainWriter struct {
	emit func(string)
	mu   deadlock.Mutex
	buf  bytes.Buffer
}

func (w *drainWriter) Write(p []byte) (n int, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf.Write(p)
	for {
		line, err := w.buf.ReadString('\n')
		if err != nil {
			if line != "" {
				w.buf.Reset()
				w.buf.WriteString(line)
			}
			break
		}
		msg := line[:len(line)-1]
		if msg != "" {
			w.emit(msg)
		}
	}
	return len(p), nil
}

// CordonNode marks the node as unschedulable.
func (s *DrainService) CordonNode(ctx context.Context, contextName, nodeName string) error {
	return s.setSchedulable(ctx, contextName, nodeName, "cordoning a node", false)
}

// UncordonNode marks the node as schedulable.
func (s *DrainService) UncordonNode(ctx context.Context, contextName, nodeName string) error {
	return s.setSchedulable(ctx, contextName, nodeName, "uncordoning a node", true)
}

func (s *DrainService) setSchedulable(ctx context.Context, contextName, nodeName, action string, schedulable bool) error {
	return s.appService.Serve(ctx, cluster.Request{Context: contextName, Write: action}, func(ctx context.Context, id string) error {
		conn, err := s.appService.ClusterManager().GetConnection(id)
		if err != nil {
			return err
		}
		node, err := conn.Clientset.CoreV1().Nodes().Get(ctx, nodeName, metav1.GetOptions{})
		if err != nil {
			return err
		}
		helper := &drain.Helper{Ctx: ctx, Client: conn.Clientset, Out: &bytes.Buffer{}, ErrOut: &bytes.Buffer{}}
		return drain.RunCordonOrUncordon(helper, node, !schedulable)
	})
}

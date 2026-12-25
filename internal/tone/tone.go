// Package tone is the one rule for what a status word says about health
// (docs/PLUGIN_UI.md 5.3), and so for its colour: CEL's toneOf, the native
// client's list and its panels read it.
package tone

import "strings"

// Tone of a word, by its name in the vocabulary.
const (
	OK    = "ok"
	Info  = "info"
	Warn  = "warn"
	Error = "error"
)

var words = func() map[string]string {
	out := map[string]string{}
	for tone, list := range map[string]string{
		OK:    "running ready true bound active available succeeded completed healthy synced normal established deployed",
		Info:  "pending progressing reconciling issuing containercreating podinitializing updating scaling inprogress",
		Warn:  "warning degraded suspended paused terminating uninstalling unknown partiallyfailed outofsync",
		Error: "false failed error crashloopbackoff oomkilled imagepullbackoff errimagepull stalled evicted missing notready",
	} {
		for _, w := range strings.Fields(list) {
			out[w] = tone
		}
	}
	return out
}()

// longest is more than any word of the table has.
const longest = 64

// Of is the tone of a word such as "Running", whatever its case, or of what an
// init container is at ("Init:Error"); "" for one that says nothing about
// health.
func Of(word string) string {
	if len(word) > longest {
		return ""
	}
	word = strings.TrimPrefix(strings.ToLower(word), "init:")
	if strings.HasPrefix(word, "pending ") {
		return Info // what Helm is at: "Pending Upgrade"
	}
	return words[word]
}

// Rolling says whether a condition is that of a rollout which is under way. Once it is
// done, the condition of a Deployment stays True, for another reason.
func Rolling(condition map[string]any) bool {
	if condition["type"] != "Progressing" || condition["status"] != "True" {
		return false
	}
	switch condition["reason"] {
	case "NewReplicaSetCreated", "FoundNewReplicaSet", "ReplicaSetUpdated":
		return true
	}
	return false
}

// Stalled says whether a condition is that of a rollout which does not get on: its new
// pods did not come up in time, or could not be asked for. Of other kinds
// Progressing=False may say that nothing is left to do, so the reason decides.
func Stalled(condition map[string]any) bool {
	return condition["type"] == "Progressing" && condition["status"] == "False" &&
		(condition["reason"] == "ProgressDeadlineExceeded" || condition["reason"] == "ReplicaSetCreateError")
}

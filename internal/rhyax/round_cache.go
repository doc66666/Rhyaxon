package rhyax

import (
	"slices"
	"time"
)

// This cache is exclusively for follow-up work in one live relay. A new job
// still opens its own validated Git turn and recreates permissions and tools.
// No approvals, callbacks, execution state or pending requests are retained.
type roundKey struct{ session, task, actor string }
type roundTranscript struct {
	head                                string
	at                                  time.Time
	messages                            []wireMessage
	base                                transcriptBase
	role, goal, preference, debugModule string
	simple, multi                       bool
	plan                                bool
}

const (
	roundIdle         = 10 * time.Minute
	maxRoundsInMemory = 8
	maxRoundBytes     = MaxUpload + 1<<20 // transport size, not a summary trigger
)

func (j *job) roundKey() roundKey {
	if j.plan != nil {
		return roundKey{j.session, j.input.TaskID, ""}
	}
	return roundKey{j.session, j.input.TaskID, j.key}
}

func (j *job) reusable() bool {
	in := j.input
	if j.plan != nil {
		return !j.delivery && !j.plan.closed && in.planPrompt != "" && in.Tool == nil && in.Coordinate == nil
	}
	return in.TaskID != "" && (in.Role == "execute" || in.Role == "member") && (in.Simple || in.MultiProject) &&
		!j.timer && !in.Unsandboxed && in.Context == "" && in.Quote == nil && len(j.images) == 0 && j.scope != nil
}

// Called under Engine.mu. The clock handles idle expiry even without traffic.
func (e *Engine) pruneTranscripts(now time.Time) {
	for key, entry := range e.rounds {
		if entry.plan {
			if e.stopped || now.Sub(entry.at) >= roundIdle {
				delete(e.rounds, key)
			}
			continue
		}
		t := e.project(key.task)
		if e.stopped || t == nil || t.Relay.Paused || t.Relay.Fallback != "" || t.Relay.Root != e.state.Workspace || now.Sub(entry.at) >= roundIdle {
			delete(e.rounds, key)
		}
	}
}

// A cache entry is consumed once. Never bypass a merge, explicit historical
// branch, changed tool scope, role change or preference update.
func (e *Engine) takeTranscript(j *job) {
	if len(e.rounds) == 0 || !j.reusable() {
		return
	}
	key := j.roundKey()
	entry, ok := e.rounds[key]
	if !ok {
		return
	}
	delete(e.rounds, key)
	in := j.input
	// A plan keeps its grant-local role and instructions while each new
	// handoff is a user delta. checkRound still verifies the system prefix.
	same := entry.role == in.Role && entry.goal == in.Goal
	if j.plan != nil {
		same = entry.plan && (entry.role == "delegate") == (in.Role == "delegate")
	}
	if len(j.parents) != 1 || j.reworkMerge || entry.head != j.parents[0] || time.Since(entry.at) >= roundIdle ||
		!same || entry.preference != in.Preference ||
		entry.debugModule != in.DebugModule || entry.simple != in.Simple || entry.multi != in.MultiProject {
		return
	}
	j.chatLog.messages = entry.messages
	if j.plan != nil {
		j.chatLog.previousPlan = entry.goal
	}
	j.chatLog.base = entry.base
	// Plan inbox cursors belong to one invocation. Prior corrections are
	// already in the retained messages and the follow-up's full checkpoint.
	if j.plan != nil {
		j.chatLog.base.guidance = ""
	}
	j.chatLog.rework = true
}

// Keep complete exchanges only. The provider's tool protocol stays in RAM
// for this active task; Git, the console and telemetry never see that protocol.
func (e *Engine) keepTranscript(j *job, head, result string) {
	if m, ok := e.currentModel().(*ChatModel); j.plan == nil && (!ok || m.bundled) {
		return
	}
	if !j.reusable() || head == "" || result == "" || len(result) > maxRoundBytes {
		return
	}
	c := &j.chatLog
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.messages) == 0 || c.base.size <= 0 || c.base.size > len(c.messages) || len(c.base.images) > 0 {
		return
	}
	size := wireBytes(c.messages) + len(result) + len(c.base.history) + len(c.base.coordination) + len(c.base.guidance)
	for i := range c.messages {
		msg := &c.messages[i]
		if len(msg.Images) > 0 {
			return
		}
		size += len(msg.observation.original)
	}
	if size > maxRoundBytes {
		return
	}
	if e.rounds == nil {
		e.rounds = make(map[roundKey]roundTranscript)
	}
	if len(e.rounds) >= maxRoundsInMemory {
		var oldest roundKey
		for k, v := range e.rounds {
			if oldest.task == "" || v.at.Before(e.rounds[oldest].at) {
				oldest = k
			}
		}
		delete(e.rounds, oldest)
	}
	in := j.input
	entry := roundTranscript{
		plan: j.plan != nil,
		head: head, at: time.Now(), base: c.base,
		role: in.Role, goal: in.Goal, preference: in.Preference, debugModule: in.DebugModule,
		simple: in.Simple, multi: in.MultiProject,
		messages: append(slices.Clone(c.messages), wireMessage{Role: "assistant", Content: result}),
	}
	e.rounds[j.roundKey()] = entry
}

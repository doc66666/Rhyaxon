package rhyax

// ContextVersion is local history metadata only. Never serialize a pool.Version:
// its owner, internal run name, goal and tags may include private task details.
type ContextVersion struct {
	ID      string   `json:"id"`
	Parents []string `json:"parents"`
	Stage   string   `json:"stage"`
	At      int64    `json:"at"`
	Bytes   int64    `json:"bytes"`
}

// ContextHistory uses the same scope as the explicit "continue from" selector.
// Only the latest checkpoints are returned. Parents can lie outside this window.
func (e *Engine) ContextHistory() []ContextVersion {
	e.mu.Lock()
	scope := e.owner().ID
	e.mu.Unlock()
	versions := e.pool.Recent(scope, 160)
	history := make([]ContextVersion, 0, len(versions))
	for _, v := range versions {
		history = append(history, ContextVersion{
			ID: v.ID, Parents: v.Parents, Stage: v.Stage, At: v.Time / 1e6, Bytes: v.Bytes,
		})
	}
	return history
}

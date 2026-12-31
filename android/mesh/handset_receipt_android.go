//go:build android && mesh

package mesh

// Expose delivery state, never the queued credentials, to the phone inbox.
func (n *Node) HandsetPendingContacts() map[string]bool {
	n.pendingMu.Lock()
	defer n.pendingMu.Unlock()
	ids := map[string]bool{}
	for id, r := range n.contactReplies {
		if n.validContactReply(r) {
			ids[id] = true
		}
	}
	return ids
}

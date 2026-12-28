//go:build mesh

package main

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/mesh"
)

func savedStation(dir string) (string, error) { return mesh.SavedNode(dir) }
func freshID(prefix string) string {
	var id [16]byte
	rand.Read(id[:])
	return prefix + hex.EncodeToString(id[:])
}
func validManagedNode(node, owner string) bool {
	user, id, ok := strings.Cut(node, "/")
	if !ok || user != owner || len(id) != 34 || !strings.HasPrefix(id, "d-") {
		return false
	}
	_, err := hex.DecodeString(id[2:])
	return err == nil && id == strings.ToLower(id)
}
func enrollIdentity(dir, mode string, raw []byte) (string, error) {
	saved, err := savedStation(dir)
	if err != nil {
		return "", err
	}
	owner := ""
	switch mode {
	case "create":
		if len(raw) != 0 {
			return "", c.ErrInvalid
		}
		if saved != "" {
			return saved, nil
		}
		owner = freshID("u-")
	case "join":
		var inv mesh.Invitation
		if decodeLocal(raw, &inv) != nil {
			return "", c.ErrInvalid
		}
		if err := mesh.CheckInvitation(inv, time.Now()); err != nil {
			return "", err
		}
		owner = inv.Inviter.Subject
		if inv.JoinerAudience != "own-device" || !managedOwner(owner) || !validManagedNode(inv.Inviter.Node, owner) {
			return "", c.ErrDenied
		}
		if saved != "" {
			if !validManagedNode(saved, owner) {
				return "", c.ErrConflict
			}
			return saved, nil
		}
	default:
		return "", c.ErrInvalid
	}
	return owner + "/" + freshID("d-"), nil
}

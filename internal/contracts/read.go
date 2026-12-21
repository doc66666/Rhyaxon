package contracts

import (
	"bytes"
	"encoding/json"
	"strings"
	"time"
)

// ValidPrincipal checks completeness only. Authentication belongs to the host.
func ValidPrincipal(p Principal) bool {
	for _, s := range []string{p.Subject, p.Node, p.TaskID, p.Audience} {
		if strings.TrimSpace(s) == "" {
			return false
		}
	}
	return true
}

// ValidateLocalRead checks the v1 envelope, never creates a grant. Pass the
// receiver's clock, not a timestamp advertised by the caller.
func ValidateLocalRead(p Principal, r Request, now time.Time) error {
	if !ValidPrincipal(p) || r.From != p.Node || r.To != p.Node || r.TaskID != p.TaskID {
		return ErrDenied
	}
	if r.ProtocolVersion != Version {
		return ErrUnsupported
	}
	if r.PlanVersion == 0 || r.CapabilityVersion == 0 || r.Artifact != nil || r.GrantRef != "" {
		return ErrInvalid
	}
	for _, s := range []string{r.MessageID, r.StepID, r.AttemptID, r.OperationID, r.Provider, r.Capability} {
		if strings.TrimSpace(s) == "" {
			return ErrInvalid
		}
	}
	if !r.ExpiresAt.After(now) {
		return ErrDenied
	}
	if len(r.Arguments) > 0 {
		a := bytes.TrimSpace(r.Arguments)
		if len(a) == 0 || a[0] != '{' || !json.Valid(a) {
			return ErrInvalid
		}
	}
	return nil
}

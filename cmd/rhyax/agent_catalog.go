package main

import (
	"context"
	"encoding/json"
	"strings"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	"github.com/doc66666/Rhyaxon/internal/learning"
)

func (s *station) agentCapability(ctx context.Context, op string, args json.RawMessage) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if !strings.HasPrefix(strings.TrimSpace(string(args)), "{") {
		return "", c.ErrInvalid
	}
	encode := func(v any, err error) (string, error) {
		if err != nil {
			return "", err
		}
		data, err := json.Marshal(v)
		return string(data), err
	}
	switch op {
	case "list_capabilities", "lab07_report":
		if decodeLocal(args, &struct{}{}) != nil {
			return "", c.ErrInvalid
		}
		if op == "lab07_report" {
			return encode(s.labAction(ctx, request{Op: "lab07.report"}))
		}
		caps, err := s.catalog.List(ctx, s.host.OwnerFor("directory"))
		if err != nil {
			return "", err
		}
		names := []string{}
		for _, cap := range caps {
			if cap.Online && !cap.ViewOnly {
				names = append(names, cap.Name)
			}
		}
		skills := s.skillSnapshot()
		return encode(map[string]any{"capabilities": names, "devices": s.peripherals.snapshot(), "skills": append([]string{"lab07-review"}, skills.names()...), "localSkills": skills.catalog(nil, "")}, nil)
	case "list_peers":
		if decodeLocal(args, &struct{}{}) != nil {
			return "", c.ErrInvalid
		}
		if s.link == nil {
			return "", c.ErrDisabled
		}
		return s.promptDirectory(s.link.localPeers()), nil
	case "inspect_device", "invoke_capability":
		var q struct{ Ref string }
		if decodeLocal(args, &q) != nil || q.Ref == "" {
			return "", c.ErrInvalid
		}
		if op == "invoke_capability" {
			return encode(s.readPeripheral(ctx, q.Ref, false))
		}
		for _, p := range s.peripherals.snapshot() {
			if p.Ref == q.Ref {
				return encode(p, nil)
			}
		}
		return "", c.ErrDenied
	case "search_experience":
		var q struct{ Text string }
		if decodeLocal(args, &q) != nil {
			return "", c.ErrInvalid
		}
		return encode(s.searchExperience(ctx, q.Text))
	case "search_guides":
		var q struct{ Text string }
		if decodeLocal(args, &q) != nil || strings.TrimSpace(q.Text) == "" {
			return "", c.ErrInvalid
		}
		return encode(s.guideMatches(ctx, q.Text, false))
	case "load_skill":
		var q struct{ ID string }
		if decodeLocal(args, &q) != nil || q.ID == "" {
			return "", c.ErrDenied
		}
		if q.ID == "lab07-review" {
			return learning.ReviewSkill07(), nil
		}
		if sk, ok := s.skillSnapshot()[q.ID]; ok {
			return sk.body, nil
		}
		return "", c.ErrDenied
	}
	return "", c.ErrDenied
}

func (s *station) guideMatches(ctx context.Context, text string, passage bool) ([]c.Citation, error) {
	if s.guides == nil {
		return nil, c.ErrDisabled
	}
	raw, _ := json.Marshal(c.SearchQuery{Collection: s.guides["collection"], Current: s.guides["current"], Text: text, Passage: passage})
	res, err := s.localPropose(ctx, localRead{Provider: learning.ProviderName, Capability: learning.CapabilityName, Version: 1, Arguments: raw})
	if err != nil {
		return nil, err
	}
	if res.Result == nil {
		return nil, c.ErrDenied
	}
	return res.Result.Sources, nil
}

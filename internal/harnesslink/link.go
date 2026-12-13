package harnesslink

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/yetone/magpie/internal/access"
)

func DeepLink(target string) string {
	switch target {
	case "xbots":
		return "xbots://models/connect-magpie"
	case "xfriend":
		return "xfriend://models/connect-magpie"
	}
	return ""
}

func targetName(target string) string {
	if target == "xfriend" {
		return "Xfriend"
	}
	return "Xbot"
}

type Launch struct {
	Target string `json:"target"`
	ID     string `json:"operation_id,omitempty"`
	Error  string `json:"error,omitempty"`
}

// Prepare opens a separate operation for each application under one lock. A
// busy request for one destination leaves the other destination actionable.
func Prepare(ctx context.Context, targets, models []string) ([]Launch, error) {
	if len(targets) == 0 || len(targets) > 2 || len(models) == 0 || len(models) > MaxModels {
		return nil, ErrInput
	}
	if DeepLink(targets[0]) == "" || len(targets) == 2 && (DeepLink(targets[1]) == "" || targets[0] == targets[1]) {
		return nil, ErrInput
	}
	base, err := currentBase()
	if err != nil {
		return nil, err
	}
	rows, err := readCatalog(ctx, base, "")
	if err != nil {
		return nil, err
	}
	available := make(map[string]bool, len(rows))
	for _, row := range rows {
		available[row.ID] = true
	}
	selected := slices.Clone(models)
	slices.Sort(selected)
	for i, model := range selected {
		if !available[model] {
			return nil, ErrCatalog
		}
		if i > 0 && model == selected[i-1] {
			return nil, ErrInput
		}
	}
	launch := make([]Launch, 0, len(targets))
	err = withSession(func(s *session) error {
		for _, target := range targets {
			op := s.Operations[target]
			if op.live() && slices.Equal(op.Models, selected) && op.Base == base {
				launch = append(launch, Launch{Target: target, ID: op.ID})
				continue
			}
			if op.live() && op.Profile != "" {
				launch = append(launch, Launch{Target: target, Error: ErrBusy.Error()})
				continue
			}
			if err := op.revokeProvisional(); err != nil {
				launch = append(launch, Launch{Target: target, Error: ErrStore.Error()})
				continue
			}
			id, err := identifier()
			if err != nil {
				return err
			}
			s.Operations[target] = operation{ID: id, State: "waiting", Deadline: time.Now().Add(lease), Base: base, Models: selected}
			launch = append(launch, Launch{Target: target, ID: id})
		}
		return s.save()
	})
	return launch, err
}

func (op operation) live() bool {
	return (op.State == "waiting" || op.State == "committing") && time.Now().Before(op.Deadline)
}

func (op operation) revokeProvisional() error {
	if op.State != "connected" && !op.Reuse && op.KeyID != "" {
		return access.RevokeHarnessKey(op.KeyID)
	}
	return nil
}

func (s *session) targetConnection(target, profile string) int {
	return slices.IndexFunc(s.Connections, func(c connection) bool { return c.Target == target && c.Profile == profile })
}

type claimResult struct {
	Version     int               `json:"version"`
	OperationID string            `json:"operation_id"`
	SourceID    string            `json:"source_id"`
	BaseURL     string            `json:"base_url"`
	CallerKey   string            `json:"caller_key"`
	Models      []json.RawMessage `json:"models"`
}

func claim(ctx context.Context, p params) (claimResult, error) {
	var out claimResult
	var op operation
	err := withSession(func(s *session) error {
		op = s.Operations[p.Target]
		if op.ID == "" || op.State != "waiting" {
			return ErrPending
		}
		if !op.live() {
			return ErrExpired
		}
		if op.Profile != "" && op.Profile != p.Profile {
			return ErrBusy
		}
		var key access.Issued
		fresh := false
		if op.KeyID != "" {
			var err error
			key, err = access.ReadHarnessKey(op.KeyID)
			if err != nil {
				return ErrStore
			}
		} else {
			if i := s.targetConnection(p.Target, p.Profile); i >= 0 {
				c := s.Connections[i]
				if c.Base == op.Base && slices.Equal(c.Models, op.Models) {
					key, _ = access.ReadHarnessKey(c.KeyID)
					op.Reuse = key.ID != "" && slices.Equal(key.Models, op.Models)
				}
			}
			if !op.Reuse {
				var err error
				key, err = access.HarnessKey(targetName(p.Target), op.Models)
				if err != nil {
					return ErrStore
				}
				fresh = true
			}
			op.Profile, op.KeyID = p.Profile, key.ID
			s.Operations[p.Target] = op
			if err := s.save(); err != nil {
				if fresh {
					_ = access.RevokeHarnessKey(key.ID)
				}
				return err
			}
		}
		out = claimResult{Version: Version, OperationID: op.ID, SourceID: s.SourceID, BaseURL: op.Base, CallerKey: key.Key}
		return nil
	})
	if err != nil {
		return claimResult{}, err
	}
	rows, err := readCatalog(ctx, op.Base, out.CallerKey)
	if err == nil {
		out.Models = make([]json.RawMessage, 0, len(rows))
		selected := make([]string, 0, len(rows))
		for _, row := range rows {
			selected = append(selected, row.ID)
			out.Models = append(out.Models, row.raw)
		}
		slices.Sort(selected)
		if !slices.Equal(op.Models, selected) {
			err = ErrCatalog
		}
	}
	if err != nil {
		p.Operation, p.Reason = op.ID, err.Error()
		_ = abort(p)
		return claimResult{}, err
	}
	return out, nil
}

func (s *session) finish(target string, op operation) {
	i := s.targetConnection(target, op.Profile)
	c := connection{ID: op.ID, Target: target, Profile: op.Profile, Base: op.Base, Models: op.Models, KeyID: op.KeyID}
	if i >= 0 {
		c.ID = s.Connections[i].ID
		s.Connections[i] = c
	} else {
		s.Connections = append(s.Connections, c)
	}
	op.State = "connected"
	s.Operations[target] = op
	now := time.Now()
	s.Receipts = slices.DeleteFunc(s.Receipts, func(r receipt) bool { return now.Sub(r.At) > 24*time.Hour })
	s.Receipts = append(s.Receipts, receipt{ID: op.ID, Target: target, Profile: op.Profile, At: now})
}

func (s *session) recoverCommits() error {
	dirty := false
	for target, op := range s.Operations {
		if op.State != "committing" {
			continue
		}
		if key, err := access.ReadHarnessKey(op.KeyID); err == nil && key.Expires.IsZero() {
			s.finish(target, op)
			dirty = true
		}
	}
	if dirty {
		return s.save()
	}
	return nil
}

func commit(p params) error {
	return withSession(func(s *session) error {
		if slices.ContainsFunc(s.Receipts, func(r receipt) bool {
			return r.ID == p.Operation && r.Target == p.Target && r.Profile == p.Profile
		}) {
			return nil
		}
		op := s.Operations[p.Target]
		if op.ID != p.Operation || op.Profile != p.Profile || op.KeyID == "" {
			return ErrPending
		}
		if !op.live() {
			return ErrExpired
		}
		if op.Reuse {
			if _, err := access.ReadHarnessKey(op.KeyID); err != nil {
				return ErrStore
			}
			s.finish(p.Target, op)
			return s.save()
		}
		op.State = "committing"
		s.Operations[p.Target] = op
		if err := s.save(); err != nil {
			return err
		}
		previous := ""
		if i := s.targetConnection(p.Target, p.Profile); i >= 0 {
			previous = s.Connections[i].KeyID
		}
		if err := access.CommitHarnessKey(op.KeyID, previous); err != nil {
			return ErrStore
		}
		s.finish(p.Target, op)
		// Once the key is active this commit succeeded. The durable intent above
		// repairs the receipt and status if saving the bookkeeping fails here.
		_ = s.save()
		return nil
	})
}

func abort(p params) error {
	return withSession(func(s *session) error {
		op := s.Operations[p.Target]
		if op.ID != p.Operation || op.Profile != p.Profile || op.State == "connected" {
			return ErrPending
		}
		if err := op.revokeProvisional(); err != nil {
			return ErrStore
		}
		op.State, op.Reason = "failed", abortReason(p.Reason)
		s.Operations[p.Target] = op
		return s.save()
	})
}

func abortReason(code string) string {
	switch code {
	case "HARNESS_APP_UNAVAILABLE", "HARNESS_GATEWAY_UNAVAILABLE", "HARNESS_MODELS_CHANGED", "HARNESS_PAIRING_BUSY", "HARNESS_LOGIN_REQUIRED", "HARNESS_STORAGE_UNAVAILABLE", "HARNESS_TARGET_BUSY", "HARNESS_TARGET_UNAVAILABLE":
		return code
	default:
		return "HARNESS_TARGET_FAILED"
	}
}

// LaunchFailed records an OS open error only if no destination has claimed the
// request. A concurrent launch that reached the app can still succeed.
func LaunchFailed(target, id string) {
	_ = abort(params{Target: target, Operation: id, Reason: "HARNESS_APP_UNAVAILABLE"})
}

type LinkStatus struct {
	Target         string   `json:"target"`
	ID             string   `json:"id"`
	Models         []string `json:"models"`
	Active         bool     `json:"active"`
	NeedsReconnect bool     `json:"needs_reconnect,omitempty"`
}

type RequestStatus struct {
	Target   string    `json:"target"`
	ID       string    `json:"id"`
	State    string    `json:"state"`
	Reason   string    `json:"reason,omitempty"`
	Deadline time.Time `json:"deadline"`
}

type Status struct {
	Connections []LinkStatus    `json:"connections"`
	Requests    []RequestStatus `json:"requests"`
}

func CurrentStatus() (Status, error) {
	out := Status{Connections: []LinkStatus{}, Requests: []RequestStatus{}}
	base, _ := currentBase()
	err := withSession(func(s *session) error {
		for _, c := range s.Connections {
			_, err := access.ReadHarnessKey(c.KeyID)
			out.Connections = append(out.Connections, LinkStatus{
				Target: c.Target, ID: c.ID, Models: c.Models, Active: err == nil, NeedsReconnect: c.Base != base,
			})
		}
		for _, target := range []string{"xbots", "xfriend"} {
			op, ok := s.Operations[target]
			if !ok {
				continue
			}
			state, reason := op.State, op.Reason
			if state == "waiting" || state == "committing" {
				state = "waiting"
				if !op.live() {
					state, reason = "failed", ErrExpired.Error()
				}
			}
			out.Requests = append(out.Requests, RequestStatus{Target: target, ID: op.ID, State: state, Reason: reason, Deadline: op.Deadline})
		}
		return nil
	})
	return out, err
}

func Disconnect(id string) error {
	if len(id) != 32 || strings.ContainsAny(id, "/\\") {
		return ErrInput
	}
	return withSession(func(s *session) error {
		i := slices.IndexFunc(s.Connections, func(c connection) bool { return c.ID == id })
		if i < 0 {
			return ErrPending
		}
		c := s.Connections[i]
		op := s.Operations[c.Target]
		if op.live() && (op.Profile == "" || op.Profile == c.Profile) {
			if err := op.revokeProvisional(); err != nil {
				return ErrStore
			}
			op.State = "cancelled"
			s.Operations[c.Target] = op
			if err := s.save(); err != nil {
				return err
			}
		}
		if err := access.RevokeHarnessKey(c.KeyID); err != nil {
			return ErrStore
		}
		// Keep the saved selection and binding for the next reconnect.
		return nil
	})
}

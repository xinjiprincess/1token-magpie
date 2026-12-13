// Package harnesslink pairs the local desktop with a Magpie caller key. The
// desktop creates the request, and the destination consumes it over stdio.
package harnesslink

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/yetone/magpie/internal/edit"
	"github.com/yetone/magpie/internal/filelock"
	"github.com/yetone/magpie/internal/settings"
)

const (
	Version   = 1
	MaxModels = 500
	lease     = 5 * time.Minute
)

type problem string

func (e problem) Error() string { return string(e) }

const (
	ErrInput   problem = "HARNESS_INVALID_REQUEST"
	ErrGateway problem = "HARNESS_GATEWAY_UNAVAILABLE"
	ErrCatalog problem = "HARNESS_MODELS_CHANGED"
	ErrBusy    problem = "HARNESS_PAIRING_BUSY"
	ErrPending problem = "HARNESS_NO_PENDING_REQUEST"
	ErrExpired problem = "HARNESS_PAIRING_EXPIRED"
	ErrStore   problem = "HARNESS_STORAGE_UNAVAILABLE"
)

type operation struct {
	ID       string    `json:"id"`
	State    string    `json:"state"`
	Deadline time.Time `json:"deadline"`
	Base     string    `json:"base"`
	Models   []string  `json:"models"`
	Profile  string    `json:"profile,omitempty"`
	KeyID    string    `json:"key_id,omitempty"`
	Reuse    bool      `json:"reuse,omitempty"`
	Reason   string    `json:"reason,omitempty"`
}

type connection struct {
	ID      string   `json:"id"`
	Target  string   `json:"target"`
	Profile string   `json:"profile"`
	Base    string   `json:"base"`
	Models  []string `json:"models"`
	KeyID   string   `json:"key_id"`
}

type state struct {
	SourceID    string               `json:"source_id"`
	Operations  map[string]operation `json:"operations"`
	Connections []connection         `json:"connections,omitempty"`
	// Receipts survive replacing the latest request for a target. They let a
	// destination confirm a commit whose reply was dropped without rotating keys.
	Receipts []receipt `json:"receipts,omitempty"`
}

type receipt struct {
	ID      string    `json:"id"`
	Target  string    `json:"target"`
	Profile string    `json:"profile"`
	At      time.Time `json:"at"`
}

func identifier() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", ErrStore
	}
	return hex.EncodeToString(b[:]), nil
}

type session struct {
	state
	path string
}

func (s *session) save() error {
	b, err := json.Marshal(s.state)
	if err == nil {
		err = edit.WriteAtomic(s.path, b)
	}
	if err != nil {
		return ErrStore
	}
	return nil
}

// withSession refuses an unavailable cross-process lock rather than writing a
// stale copy. The file holds key identifiers only, never key values.
func withSession(fn func(*session) error) error {
	dir := filepath.Join(settings.Dir(), "harness-link")
	if err := privateDirectory(dir); err != nil {
		return ErrStore
	}
	unlock, held := filelock.Lock(filepath.Join(dir, "state.lock"), time.Second)
	if !held {
		return ErrBusy
	}
	defer unlock()
	s := session{path: filepath.Join(dir, "state.json")}
	if info, err := os.Lstat(s.path); err == nil && !info.Mode().IsRegular() {
		return ErrStore
	}
	b, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		s.SourceID, err = identifier()
	} else if err == nil {
		err = json.Unmarshal(b, &s.state)
	}
	if err != nil || s.SourceID == "" {
		return ErrStore
	}
	if s.Operations == nil {
		s.Operations = make(map[string]operation)
	}
	if err := s.recoverCommits(); err != nil {
		return err
	}
	return fn(&s)
}

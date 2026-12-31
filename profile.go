package main

import (
	"crypto/rand"
	"errors"
	"net/http"
	"strings"

	"github.com/lvdousha26/diffrail/internal/profile"
	"github.com/lvdousha26/diffrail/internal/provider"
)

// The opaque revision identifies the exact saved configuration a user saw.
// It is independent of the key, topic cache and short-lived review session.
type modelSettings struct {
	BaseURL string `json:"baseUrl"`
	Model   string `json:"model"`
	Key     string `json:"key"`
	SavedID string `json:"savedId"`
}

var (
	errProfileChanged = errors.New("saved AI settings changed")
	errProfileStore   = errors.New("saved AI settings unavailable")
)

func profileFailure(w http.ResponseWriter, err error) {
	switch err {
	case errProfileStore:
		fail(w, http.StatusServiceUnavailable, err.Error())
	case errProfileChanged:
		fail(w, http.StatusUnprocessableEntity, err.Error())
	default:
		fail(w, http.StatusBadRequest, err.Error())
	}
}

func currentProfile(id string) bool {
	p, err := profile.Load()
	return err == nil && p.ID == id
}

// This is a UI hint only. Recheck the saved ID and grant before sending.
func startupEnabled() bool { return profile.HasStartup() }

func startupAllowed(savedID string) bool {
	return profile.StartupFor(savedID) && currentProfile(savedID)
}

func (m *modelSettings) restore() error {
	return m.restoreSaved(false)
}

func (m *modelSettings) restoreStartup() error {
	return m.restoreSaved(true)
}

func (m *modelSettings) restoreSaved(startup bool) error {
	p, err := profile.Load()
	if err != nil {
		return errProfileStore
	}
	if startup && (p.Model != strings.TrimSpace(m.Model) || !profile.StartupFor(p.ID)) {
		return errProfileChanged
	}
	return m.bind(p)
}

// A model may change within the same endpoint. Even a path or port change
// requires fresh credentials. Never use a missing key as implicit consent.
func (m *modelSettings) bind(p profile.Profile) error {
	if m.Key != "" {
		return errors.New("invalid AI settings")
	}
	if p.ID == "" || p.ID != m.SavedID || p.BaseURL != strings.TrimSpace(m.BaseURL) {
		return errProfileChanged
	}
	m.Key = p.Key
	return nil
}

type profileRequest struct {
	modelSettings
	Action     string `json:"action"`
	ExpectedID string `json:"expectedId"`
	AutoOpen   *bool  `json:"autoOpen"`
}

func modelProfile(w http.ResponseWriter, r *http.Request) {
	var q profileRequest
	if !decodeRequest(w, r, 64<<10, &q) {
		return
	}
	switch q.Action {
	case "read", "delete", "startup":
		if q.modelSettings != (modelSettings{}) || q.Action == "read" && q.ExpectedID != "" ||
			(q.Action == "startup") != (q.AutoOpen != nil) || q.Action == "startup" && q.ExpectedID == "" {
			fail(w, http.StatusBadRequest, "invalid AI settings")
			return
		}
	case "save":
	default:
		fail(w, http.StatusBadRequest, "invalid AI settings")
		return
	}
	if !profile.Supported {
		if q.Action == "read" {
			sendJSON(w, http.StatusOK, map[string]bool{"supported": false, "autoOpen": false})
		} else {
			profileFailure(w, errProfileStore)
		}
		return
	}
	p, err := q.apply()
	if err != nil {
		profileFailure(w, err)
		return
	}
	// Explicit allowlist: the browser never receives the saved secret.
	sendJSON(w, http.StatusOK, map[string]any{
		"supported": true, "savedId": p.ID, "baseUrl": p.BaseURL, "model": p.Model, "hasKey": p.Key != "",
		"autoOpen": profile.StartupFor(p.ID),
	})
}

func (q profileRequest) apply() (profile.Profile, error) {
	var empty profile.Profile
	if q.Action != "read" {
		// Standalone and DSH viewers can share this record across processes.
		// Protect the revision check and the write as one operation.
		unlock, err := profile.Lock()
		if err != nil {
			return empty, errProfileStore
		}
		defer unlock()
	}
	p, err := profile.Load()
	// An unreadable record can be removed explicitly, never used or
	// overwritten as though it were a fresh installation.
	if err != nil && !(q.Action == "delete" && q.ExpectedID == "") {
		return empty, errProfileStore
	}
	if q.Action == "read" {
		return p, nil
	}
	if q.ExpectedID != p.ID {
		return empty, errProfileChanged
	}
	if q.Action == "startup" {
		if profile.SetStartup(p.ID, *q.AutoOpen) != nil {
			return empty, errProfileStore
		}
		return p, nil
	}
	if q.Action == "delete" {
		if profile.Delete() != nil {
			return empty, errProfileStore
		}
		return empty, nil
	}
	q.BaseURL, q.Model = strings.TrimSpace(q.BaseURL), strings.TrimSpace(q.Model)
	if q.SavedID != "" {
		if err := q.bind(p); err != nil {
			return empty, err
		}
	}
	if _, err := provider.New(q.BaseURL, q.Model, q.Key); err != nil {
		return empty, err
	}
	if len(q.Key) >= 8 && (strings.Contains(q.BaseURL, q.Key) || strings.Contains(q.Model, q.Key)) {
		return empty, errors.New("invalid AI settings")
	}
	next := profile.Profile{ID: rand.Text(), BaseURL: q.BaseURL, Model: q.Model, Key: q.Key}
	// Authorize only this new ID. Neither an interrupted save nor an old
	// viewer replacing the profile can transfer a previous grant.
	wasEnabled := profile.StartupFor(p.ID)
	if profile.SetStartup(next.ID, q.AutoOpen != nil && *q.AutoOpen) != nil {
		return empty, errProfileStore
	}
	if profile.Save(next) != nil {
		// If rollback also fails, the unmatched ID keeps startup disabled.
		_ = profile.SetStartup(p.ID, wasEnabled)
		return empty, errProfileStore
	}
	return next, nil
}

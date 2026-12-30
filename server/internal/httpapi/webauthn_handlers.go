// Passkeys (H20): registering/removing an account's own authenticators,
// plus signing in with one instead of a password. Login uses a
// discoverable (passwordless) ceremony -- the browser's platform/security
// key prompts for *which* passkey to use, so no username field is needed
// up front, unlike the email 2FA code flow this sits alongside.
package httpapi

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"p2pcalls/server/internal/auth"
)

const (
	webauthnPurposeRegister = "register"
	webauthnPurposeLogin    = "login"
)

func (s *Server) handleWebAuthnRegisterBegin(w http.ResponseWriter, r *http.Request) {
	if s.webauthn == nil {
		writeError(w, http.StatusServiceUnavailable, "passkeys are not configured on this server")
		return
	}
	self := userFromContext(r)
	wu, err := s.auth.WebAuthnUserFor(self.ID)
	if err != nil || wu == nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	creation, session, err := s.webauthn.BeginRegistration(
		wu,
		webauthn.WithResidentKeyRequirement(protocol.ResidentKeyRequirementPreferred),
	)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not start passkey registration")
		return
	}
	userID := self.ID
	token, err := s.auth.SaveWebAuthnSession(&userID, webauthnPurposeRegister+sessionBinding(r), session)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if s.prepareSecurityAction(w, r) {
		writeJSON(w, http.StatusOK, map[string]any{"token": token, "options": creation.Response})
	}
}

type webauthnRegisterFinishRequest struct {
	Token      string          `json:"token"`
	Name       string          `json:"name"`
	Credential json.RawMessage `json:"credential"`
}

func (s *Server) handleWebAuthnRegisterFinish(w http.ResponseWriter, r *http.Request) {
	if s.webauthn == nil {
		writeError(w, http.StatusServiceUnavailable, "passkeys are not configured on this server")
		return
	}
	self := userFromContext(r)

	var req webauthnRegisterFinishRequest
	if err := decodeJSON(r, &req); err != nil || req.Token == "" || len(req.Credential) == 0 {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	session, userID, err := s.auth.ConsumeWebAuthnSession(req.Token, webauthnPurposeRegister+sessionBinding(r))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if session == nil || userID == nil || *userID != self.ID {
		writeError(w, http.StatusBadRequest, "registration challenge expired or invalid, try again")
		return
	}

	wu, err := s.auth.WebAuthnUserFor(self.ID)
	if err != nil || wu == nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	parsed, err := protocol.ParseCredentialCreationResponseBytes(req.Credential)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid passkey response")
		return
	}
	cred, err := s.webauthn.CreateCredential(wu, *session, parsed)
	if err != nil {
		writeError(w, http.StatusBadRequest, "could not verify passkey")
		return
	}
	name := req.Name
	if name == "" {
		name = "Passkey"
	}
	if !s.checkSecurityAction(w, r, "passkey-add", true, true) {
		return
	}
	if err := s.auth.SaveWebAuthnCredential(self.ID, name, cred); err != nil {
		writeError(w, http.StatusInternalServerError, "could not save passkey")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]bool{"registered": true})
}

func passkeyView(c auth.WebAuthnCredentialInfo) map[string]any {
	view := map[string]any{
		"id":        c.ID,
		"name":      c.Name,
		"createdAt": c.CreatedAt,
	}
	if c.LastUsedAt != nil {
		view["lastUsedAt"] = *c.LastUsedAt
	}
	return view
}

func (s *Server) handleListPasskeys(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	self := userFromContext(r)
	creds, err := s.auth.ListWebAuthnCredentials(self.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	views := make([]map[string]any, 0, len(creds))
	for _, c := range creds {
		views = append(views, passkeyView(c))
	}
	writeJSON(w, http.StatusOK, views)
}

func (s *Server) handleDeletePasskey(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid passkey id")
		return
	}
	self := userFromContext(r)
	if err := s.auth.DeleteWebAuthnCredential(self.ID, id); err != nil {
		writeError(w, http.StatusInternalServerError, "could not remove passkey")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleWebAuthnLoginBegin starts a discoverable (passwordless) login --
// no username needed, the browser lets the user pick from whichever
// passkeys it already knows for this site.
func (s *Server) handleWebAuthnLoginBegin(w http.ResponseWriter, r *http.Request) {
	if s.webauthn == nil {
		writeError(w, http.StatusServiceUnavailable, "passkeys are not configured on this server")
		return
	}
	assertion, session, err := s.webauthn.BeginDiscoverableLogin()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not start passkey login")
		return
	}
	token, err := s.auth.SaveWebAuthnSession(nil, webauthnPurposeLogin, session)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"token": token, "options": assertion.Response})
}

type webauthnLoginFinishRequest struct {
	Token      string          `json:"token"`
	Credential json.RawMessage `json:"credential"`
}

func (s *Server) handleWebAuthnLoginFinish(w http.ResponseWriter, r *http.Request) {
	if s.webauthn == nil {
		writeError(w, http.StatusServiceUnavailable, "passkeys are not configured on this server")
		return
	}
	var req webauthnLoginFinishRequest
	if err := decodeJSON(r, &req); err != nil || req.Token == "" || len(req.Credential) == 0 {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	session, _, err := s.auth.ConsumeWebAuthnSession(req.Token, webauthnPurposeLogin)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if session == nil {
		writeError(w, http.StatusBadRequest, "login challenge expired or invalid, try again")
		return
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(req.Credential)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid passkey response")
		return
	}

	handler := func(rawID, userHandle []byte) (webauthn.User, error) {
		wu, err := s.auth.FindWebAuthnCredentialOwner(rawID)
		if err != nil || wu == nil {
			return nil, auth.ErrInvalidCredentials
		}
		return wu, nil
	}
	user, cred, err := s.webauthn.ValidatePasskeyLogin(handler, *session, parsed)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "passkey login failed")
		return
	}
	wu, ok := user.(*auth.WebAuthnUser)
	if !ok {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if err := s.auth.UpdateWebAuthnCredential(cred); err != nil {
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if err := s.startSession(w, r, wu.AccountUser); err != nil {
		writeError(w, http.StatusInternalServerError, "could not start session")
		return
	}
	s.notifyLogin(wu.AccountUser, r)
	writeJSON(w, http.StatusOK, userView(wu.AccountUser))
}

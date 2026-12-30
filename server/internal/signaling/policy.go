package signaling

import (
	"context"
	"errors"
	"strings"
	"time"

	"p2pcalls/server/internal/conference"
)

var (
	ErrNoConference    = errors.New("Войдите в конференцию")
	ErrNoPermission    = errors.New("Изменять настройки может только организатор")
	ErrInvalidSettings = errors.New("Некорректные настройки конференции")
	ErrNoParticipant   = errors.New("Участник недоступен")
)

type ParticipantRights struct {
	Rights conference.Permissions `json:"rights"`
	Custom bool                   `json:"custom"`
}

type PolicyView struct {
	Limited   bool                   `json:"limited"`
	CanManage bool                   `json:"canManage"`
	Title     string                 `json:"title"`
	Rights    conference.Permissions `json:"rights"`
	conference.Settings
	// P2PAllowed/P2PLimitHeight/P2PLimitFPS are the effective ceiling for this
	// participant: an equal conference allows the technical maximum, an
	// owner-run one only what the owner enabled. Resolved server-side so the
	// client never has to re-derive the rule. Named separately from the
	// configured Settings fields, which hold what the owner chose (and are
	// meaningless in an equal conference).
	P2PAllowed     bool `json:"p2pAllowed"`
	P2PLimitHeight int  `json:"p2pLimitHeight"`
	P2PLimitFPS    int  `json:"p2pLimitFps"`
	// LocalRecordingAllowed is resolved the same way: always true in an equal
	// conference, otherwise whatever the owner enabled.
	LocalRecordingAllowed bool                         `json:"localRecordingAllowed"`
	Members               map[string]ParticipantRights `json:"members,omitempty"`
}

func (r *Room) managerLocked() int64 {
	if r.policy.Limited {
		return r.policy.OwnerID
	}
	if len(r.joinOrder) != 0 {
		return r.joinOrder[0]
	}
	return 0
}

func (r *Room) policyView(id int64) PolicyView {
	r.mu.RLock()
	defer r.mu.RUnlock()
	allowed, maxHeight, maxFPS := r.policy.P2PLimit()
	v := PolicyView{
		Limited: r.policy.Limited, CanManage: id == r.managerLocked(), Title: r.policy.Title,
		Rights: r.policy.Rights(id), Settings: r.policy.Settings,
		P2PAllowed: allowed, P2PLimitHeight: maxHeight, P2PLimitFPS: maxFPS,
		LocalRecordingAllowed: r.policy.LocalRecordingAllowed(),
	}
	if v.CanManage && v.Limited {
		v.Members = make(map[string]ParticipantRights)
		for _, member := range r.participants {
			if member.UserID == id {
				continue
			}
			_, custom := r.policy.Overrides[member.UserID]
			v.Members[member.Username] = ParticipantRights{Rights: r.policy.Rights(member.UserID), Custom: custom}
		}
	}
	return v
}

func (r *Room) announcePolicy(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	for _, member := range r.snapshot() {
		_ = member.send(ctx, map[string]any{"type": "conference-policy", "policy": r.policyView(member.UserID)})
	}
}

func (h *Hub) activeConference(code string) *Room {
	if strings.HasPrefix(strings.ToLower(code), "call-") {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.rooms[code]
}

func (h *Hub) Permissions(code, username, session string) (bool, conference.Permissions) {
	room := h.activeConference(code)
	if room == nil {
		return false, 0
	}
	room.mu.RLock()
	defer room.mu.RUnlock()
	for _, member := range room.participants {
		if member.Username == username && member.Session == session {
			return true, room.policy.Rights(member.UserID)
		}
	}
	return false, 0
}

func (h *Hub) WithRecordingScope(code, username, session string, use func(conference.RecordingScope) error) error {
	room := h.activeConference(code)
	if room == nil {
		return conference.ErrRecordingPermission
	}
	room.joinMu.Lock()
	defer room.joinMu.Unlock()
	scope := conference.RecordingScope{Session: room.sessionID}
	present := false
	seen := make(map[int64]bool)
	for _, member := range room.snapshot() {
		if member.Username == username && member.Session == session {
			scope.Rights = room.policyView(member.UserID).Rights
			present = true
		}
		if seen[member.UserID] {
			continue
		}
		seen[member.UserID] = true
		scope.Members = append(scope.Members, conference.RecordingMember{ID: member.UserID, DisplayName: member.DisplayName})
	}
	if !present {
		return conference.ErrRecordingPermission
	}
	return use(scope)
}

func (h *Hub) BroadcastLimit(code string) int {
	room := h.activeConference(code)
	if room == nil {
		return 0
	}
	room.mu.RLock()
	defer room.mu.RUnlock()
	return room.policy.BroadcastLimit
}

func (h *Hub) MediaPolicy(code, participant string) (session string, rights conference.Permissions, limited, suppressVideo bool) {
	room := h.activeConference(code)
	if room == nil {
		return "", 0, false, false
	}
	room.mu.RLock()
	defer room.mu.RUnlock()
	member := room.participants[participant]
	if member == nil {
		return "", 0, false, false
	}
	return member.Session, room.policy.Rights(member.UserID), room.policy.Limited,
		room.policy.Limited && room.policy.SuppressOtherVideo && room.policy.OwnerID != member.UserID
}

func (h *Hub) Policy(code string, userID int64) (PolicyView, error) {
	room := h.activeConference(code)
	if room == nil || !room.hasAccount(userID) {
		return PolicyView{}, ErrNoConference
	}
	return room.policyView(userID), nil
}

func (h *Hub) SetTitle(ctx context.Context, code string, id int64, username, session, title string) (PolicyView, error) {
	room := h.activeConference(code)
	if room == nil {
		return PolicyView{}, ErrNoConference
	}
	room.joinMu.Lock()
	defer room.joinMu.Unlock()
	present, _ := h.Permissions(code, username, session)
	if !present {
		return PolicyView{}, ErrNoConference
	}
	view := room.policyView(id)
	if view.Limited && !view.CanManage {
		return PolicyView{}, ErrNoPermission
	}
	title, valid := conference.NormalizeTitle(title)
	if !valid {
		return PolicyView{}, ErrInvalidSettings
	}
	if title == "" {
		title = "Конференция " + code
	}
	if err := h.archive.RenameCommon(code, title); err != nil {
		return PolicyView{}, err
	}
	room.mu.Lock()
	room.policy.Title = title
	room.mu.Unlock()
	room.announcePolicy(ctx)
	return room.policyView(id), nil
}

func (h *Hub) SetPolicy(ctx context.Context, code string, userID int64, settings conference.Settings) (PolicyView, error) {
	room := h.activeConference(code)
	if room == nil {
		return PolicyView{}, ErrNoConference
	}
	room.joinMu.Lock()
	defer room.joinMu.Unlock()
	if !room.hasAccount(userID) {
		return PolicyView{}, ErrNoConference
	}
	current := room.policyView(userID)
	if !current.CanManage {
		return PolicyView{}, ErrNoPermission
	}
	if !settings.Valid() || (!current.Limited && settings.SuppressOtherVideo) {
		return PolicyView{}, ErrInvalidSettings
	}
	if !current.Limited {
		settings.DefaultRights = current.DefaultRights
	}
	if err := h.archive.SaveSettings(code, settings); err != nil {
		return PolicyView{}, err
	}
	room.mu.Lock()
	room.policy.Settings = settings
	room.mu.Unlock()
	room.announcePolicy(ctx)
	return room.policyView(userID), nil
}

func (h *Hub) SetParticipantRights(ctx context.Context, code string, userID int64, username string, rights *conference.Permissions) (PolicyView, error) {
	room := h.activeConference(code)
	if room == nil {
		return PolicyView{}, ErrNoConference
	}
	room.joinMu.Lock()
	defer room.joinMu.Unlock()
	if !room.hasAccount(userID) {
		return PolicyView{}, ErrNoConference
	}
	current := room.policyView(userID)
	if !current.CanManage || !current.Limited {
		return PolicyView{}, ErrNoPermission
	}
	if rights != nil && *rights > conference.AllPermissions {
		return PolicyView{}, ErrInvalidSettings
	}
	var target int64
	for _, member := range room.snapshot() {
		if member.Username == username {
			target = member.UserID
			break
		}
	}
	if target == 0 || target == userID {
		return PolicyView{}, ErrNoParticipant
	}
	if err := h.archive.SaveRights(code, target, rights); err != nil {
		return PolicyView{}, err
	}
	room.mu.Lock()
	if rights == nil {
		delete(room.policy.Overrides, target)
	} else {
		room.policy.Overrides[target] = *rights
	}
	room.mu.Unlock()
	room.announcePolicy(ctx)
	return room.policyView(userID), nil
}

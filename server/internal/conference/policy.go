package conference

import (
	"database/sql"
	"errors"
)

type Permissions uint16

const (
	Microphone Permissions = 1 << iota
	Camera
	Screen
	StartRecording
	StopRecording
	Broadcast
	WriteChat

	AllPermissions          = Microphone | Camera | Screen | StartRecording | StopRecording | Broadcast | WriteChat
	DefaultPermissions      = Microphone | Camera | Screen | WriteChat
	MaxConcurrentBroadcasts = 8
)

type Settings struct {
	DefaultRights      Permissions `json:"defaultRights"`
	BroadcastLimit     int         `json:"broadcastLimit"`
	SuppressOtherVideo bool        `json:"suppressOtherVideo"`
	// P2PBroadcast allows the peer-to-peer broadcast (screen share with a
	// quality ceiling) inside a conference that has an owner. In an equal
	// conference it is always allowed and these limits do not apply.
	P2PBroadcast bool `json:"p2pBroadcast"`
	// P2PMaxHeight and P2PMaxFPS are the owner's ceiling for every participant.
	// A participant may broadcast below it, never above.
	P2PMaxHeight int `json:"p2pMaxHeight"`
	P2PMaxFPS    int `json:"p2pMaxFps"`
	// LocalRecording lets participants record the conference onto their own
	// device in an owner-run conference. In an equal conference anyone may
	// record locally without asking, so this setting does not apply there.
	LocalRecording bool `json:"localRecording"`
}

// P2P height/fps bounds. The floor is the old fixed screen-share profile, so
// lowering the ceiling never makes the feature unusable.
const (
	MinP2PHeight = 360
	MaxP2PHeight = 2160
	MinP2PFPS    = 5
	MaxP2PFPS    = 60
)

func (s Settings) Valid() bool {
	return s.DefaultRights <= AllPermissions && s.BroadcastLimit >= 1 && s.BroadcastLimit <= MaxConcurrentBroadcasts &&
		validP2PLimit(s.P2PMaxHeight, MinP2PHeight, MaxP2PHeight) &&
		validP2PLimit(s.P2PMaxFPS, MinP2PFPS, MaxP2PFPS)
}

func validP2PLimit(value, min, max int) bool {
	return value == 0 || (value >= min && value <= max)
}

// P2PLimit is the ceiling a participant may broadcast at. An equal conference
// has no owner to set one, so the technical maximum applies.
func (p Policy) P2PLimit() (allowed bool, maxHeight, maxFPS int) {
	if !p.Limited {
		return true, MaxP2PHeight, MaxP2PFPS
	}
	if !p.P2PBroadcast {
		return false, 0, 0
	}
	return true, p.P2PMaxHeight, p.P2PMaxFPS
}

// LocalRecordingAllowed reports whether this participant may record the
// conference onto their own device. An equal conference always allows it; an
// owner-run one only when the owner enabled it.
func (p Policy) LocalRecordingAllowed() bool {
	if !p.Limited {
		return true
	}
	return p.LocalRecording
}

type Policy struct {
	OwnerID int64
	Limited bool
	Title   string
	Settings
	Overrides map[int64]Permissions
}

func (p Policy) Rights(id int64) Permissions {
	if !p.Limited || (p.OwnerID != 0 && p.OwnerID == id) {
		return AllPermissions
	}
	if rights, ok := p.Overrides[id]; ok {
		return rights
	}
	return p.DefaultRights
}

func (s *Service) Policy(room string) (Policy, error) {
	var p Policy
	err := s.db.QueryRow(`SELECT COALESCE(h.owner_id,0), h.limited_mode, h.participant_permissions,
		h.broadcast_limit, h.suppress_other_video, COALESCE(NULLIF(h.title,''),c.title,'Конференция ' || h.room_code),
		h.p2p_broadcast, h.p2p_max_height, h.p2p_max_fps, h.local_recording
		FROM conference_history h LEFT JOIN chats c ON c.type='conference' AND c.conference_room_code=h.room_code
		WHERE h.room_code=$1`, room).Scan(&p.OwnerID, &p.Limited, &p.DefaultRights, &p.BroadcastLimit,
		&p.SuppressOtherVideo, &p.Title, &p.P2PBroadcast, &p.P2PMaxHeight, &p.P2PMaxFPS, &p.LocalRecording)
	if err != nil {
		return p, err
	}
	if !p.Limited {
		return p, nil
	}
	rows, err := s.db.Query(`SELECT user_id, permissions FROM conference_permissions WHERE room_code=$1`, room)
	if err != nil {
		return p, err
	}
	defer rows.Close()
	p.Overrides = make(map[int64]Permissions)
	for rows.Next() {
		var id int64
		var rights Permissions
		if err := rows.Scan(&id, &rights); err != nil {
			return p, err
		}
		p.Overrides[id] = rights
	}
	return p, rows.Err()
}

func (s *Service) RoomAdmission(room string, userID int64) (known, attended bool) {
	_ = s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM conference_history WHERE room_code=$1),
		EXISTS(SELECT 1 FROM conference_attendees WHERE room_code=$2 AND user_id=$3)`, room, room, userID).Scan(&known, &attended)
	return known, attended
}

func (s *Service) SaveSettings(room string, settings Settings) error {
	if !settings.Valid() {
		return errInvalid
	}
	_, err := s.db.Exec(`UPDATE conference_history
		SET participant_permissions=$1,broadcast_limit=$2,suppress_other_video=CASE WHEN $3 THEN 1 ELSE 0 END,
			p2p_broadcast=CASE WHEN $5 THEN 1 ELSE 0 END,p2p_max_height=$6,p2p_max_fps=$7,
			local_recording=CASE WHEN $8 THEN 1 ELSE 0 END
		WHERE room_code=$4`, settings.DefaultRights, settings.BroadcastLimit, settings.SuppressOtherVideo, room,
		settings.P2PBroadcast, settings.P2PMaxHeight, settings.P2PMaxFPS, settings.LocalRecording)
	return err
}

func (s *Service) SaveRights(room string, userID int64, rights *Permissions) error {
	if rights == nil {
		_, err := s.db.Exec(`DELETE FROM conference_permissions WHERE room_code=$1 AND user_id=$2`, room, userID)
		return err
	}
	if *rights > AllPermissions {
		return errInvalid
	}
	_, err := s.db.Exec(`INSERT INTO conference_permissions(room_code,user_id,permissions) VALUES($1,$2,$3)
		ON CONFLICT(room_code,user_id) DO UPDATE SET permissions=excluded.permissions`, room, userID, *rights)
	return err
}

func (s *Service) CanPost(room string, userID int64) (bool, error) {
	var limited bool
	var owner int64
	var rights Permissions
	err := s.db.QueryRow(`SELECT h.limited_mode, COALESCE(h.owner_id,0), COALESCE(p.permissions,h.participant_permissions)
		FROM conference_history h LEFT JOIN conference_permissions p ON p.room_code=h.room_code AND p.user_id=$1
		WHERE h.room_code=$2`, userID, room).Scan(&limited, &owner, &rights)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return !limited || owner == userID || rights&WriteChat != 0, err
}

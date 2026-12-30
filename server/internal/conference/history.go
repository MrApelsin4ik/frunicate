package conference

import (
	"strings"
	"time"
	"unicode/utf8"
)

type Entry struct {
	Room         string      `json:"room"`
	Name         string      `json:"name"`
	PersonalName string      `json:"personalName"`
	Owner        bool        `json:"owner"`
	CreatedAt    int64       `json:"createdAt"`
	LastJoinedAt int64       `json:"lastJoinedAt"`
	HasChat      bool        `json:"hasChat"`
	CanInvite    bool        `json:"canInvite"`
	Participants []Attendee  `json:"participants"`
	Recordings   []Recording `json:"recordings"`
}

type Attendee struct {
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
	Owner       bool   `json:"owner"`
}

func (s *Service) Join(room string, userID int64, displayName string, host bool) error {
	return s.JoinWithMode(room, userID, displayName, host, false)
}

func (s *Service) JoinWithMode(room string, userID int64, displayName string, host, limited bool) error {
	return s.JoinNamed(room, userID, displayName, host, limited, "")
}

func (s *Service) JoinNamed(room string, userID int64, displayName string, host, limited bool, title string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().Unix()
	var owner any
	if host {
		owner = userID
	}
	if _, err := tx.Exec(`
		INSERT INTO conference_history(room_code, owner_id, created_at, last_joined_at, limited_mode, title)
		VALUES ($1, $2, $3, $4, CASE WHEN $5 THEN 1 ELSE 0 END, $6) ON CONFLICT(room_code) DO UPDATE SET
		last_joined_at=excluded.last_joined_at, owner_id=CASE WHEN conference_history.limited_mode = 0
			THEN COALESCE(conference_history.owner_id, excluded.owner_id) ELSE conference_history.owner_id END`,
		room, owner, now, now, limited, title); err != nil {
		return err
	}
	if _, err := tx.Exec(`
		INSERT INTO conference_attendees(room_code, user_id, display_name, joined_at) VALUES ($1, $2, $3, $4)
		ON CONFLICT(room_code,user_id) DO UPDATE SET display_name=excluded.display_name`, room, userID, displayName, now); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Service) History(userID int64) ([]Entry, error) {
	rows, err := s.db.Query(`
		SELECT h.room_code, COALESCE(NULLIF(h.title,''), c.title, 'Конференция ' || h.room_code), a.personal_name,
		       COALESCE(h.owner_id=a.user_id,FALSE), h.created_at, h.last_joined_at, c.id IS NOT NULL, (h.limited_mode=0 OR COALESCE(h.owner_id=a.user_id,FALSE))
		FROM conference_attendees a JOIN conference_history h USING (room_code)
		LEFT JOIN chats c ON c.type='conference' AND c.conference_room_code=h.room_code
		WHERE a.user_id=$1 ORDER BY h.last_joined_at DESC, h.room_code`, userID)
	if err != nil {
		return nil, err
	}
	entries := make([]Entry, 0)
	for rows.Next() {
		var entry Entry
		if err := rows.Scan(&entry.Room, &entry.Name, &entry.PersonalName, &entry.Owner, &entry.CreatedAt, &entry.LastJoinedAt, &entry.HasChat, &entry.CanInvite); err != nil {
			rows.Close()
			return nil, err
		}
		entries = append(entries, entry)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	for i := range entries {
		entry := &entries[i]
		if entry.Participants, err = s.attendees(entry.Room); err != nil {
			return nil, err
		}
		if entry.Recordings, err = s.recordings(entry.Room, userID); err != nil {
			return nil, err
		}
	}
	return entries, nil
}

func (s *Service) attendees(room string) ([]Attendee, error) {
	rows, err := s.db.Query(`
		SELECT u.username, a.display_name, COALESCE(h.owner_id=a.user_id,FALSE)
		FROM conference_attendees a JOIN conference_history h USING(room_code) JOIN users u ON u.id=a.user_id
		WHERE a.room_code=$1 ORDER BY 3 DESC, a.joined_at, u.username`, room)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	people := make([]Attendee, 0)
	for rows.Next() {
		var person Attendee
		if err := rows.Scan(&person.Username, &person.DisplayName, &person.Owner); err != nil {
			return nil, err
		}
		people = append(people, person)
	}
	return people, rows.Err()
}

func NormalizeTitle(name string) (string, bool) {
	name = strings.TrimSpace(name)
	return name, utf8.RuneCountInString(name) <= 100
}

func (s *Service) Rename(room string, userID int64, name string, common bool) error {
	if common {
		return errForbidden
	}
	name, valid := NormalizeTitle(name)
	if !valid {
		return errInvalid
	}
	result, err := s.db.Exec(`UPDATE conference_attendees SET personal_name=$1 WHERE room_code=$2 AND user_id=$3`, name, room, userID)
	if err != nil {
		return err
	}
	if changed, err := result.RowsAffected(); err != nil || changed == 0 {
		return errForbidden
	}
	return nil
}

func (s *Service) RenameCommon(room, title string) error {
	title, valid := NormalizeTitle(title)
	if !valid {
		return errInvalid
	}
	if title == "" {
		title = "Конференция " + room
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE conference_history SET title=$1 WHERE room_code=$2`, title, room); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE chats SET title=$1 WHERE type='conference' AND conference_room_code=$2`, title, room); err != nil {
		return err
	}
	return tx.Commit()
}

package conference

import (
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

type Invite struct {
	Token     string `json:"token"`
	ExpiresAt *int64 `json:"expiresAt,omitempty"`
}

type Admission struct {
	Room   string `json:"room"`
	Ticket string `json:"ticket"`
}

type inviteState struct {
	room      string
	secret    string
	password  []byte
	expiresAt sql.NullInt64
}

func inviteDigest(token string) string {
	hash := sha256.Sum256([]byte(token))
	return hex.EncodeToString(hash[:])
}

func (s *Service) Invite(room string, userID int64, password string, lifetime int64) (Invite, error) {
	if (lifetime != 0 && lifetime < 60) || lifetime > 30*24*60*60 || len(password) > 72 {
		return Invite{}, errInvalid
	}
	var allowed bool
	err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM conference_history h JOIN conference_attendees a USING(room_code)
		WHERE h.room_code=$1 AND a.user_id=$2 AND (h.limited_mode=0 OR h.owner_id=a.user_id))`, room, userID).Scan(&allowed)
	if err != nil {
		return Invite{}, err
	}
	if !allowed {
		return Invite{}, errForbidden
	}
	var hash []byte
	if password != "" {
		hash, err = bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
		if err != nil {
			return Invite{}, err
		}
	}
	link := Invite{Token: token()}
	if lifetime != 0 {
		expires := time.Now().Unix() + lifetime
		link.ExpiresAt = &expires
	}
	_, err = s.db.Exec(`INSERT INTO conference_invites(token_hash,room_code,created_by,secret,password_hash,expires_at)
		VALUES($1,$2,$3,$4,$5,$6)`, inviteDigest(link.Token), room, userID, token(), hash, link.ExpiresAt)
	return link, err
}

func (s *Service) invite(token string) (inviteState, error) {
	var item inviteState
	if len(token) < 26 || len(token) > 100 {
		return item, sql.ErrNoRows
	}
	err := s.db.QueryRow(`SELECT room_code,secret,password_hash,expires_at FROM conference_invites
		WHERE token_hash=$1 AND (expires_at IS NULL OR expires_at>$2)`, inviteDigest(token), time.Now().Unix()).
		Scan(&item.room, &item.secret, &item.password, &item.expiresAt)
	return item, err
}

func (item inviteState) sign(userID, expires int64) string {
	return (linkAccess{secret: item.secret}).sign(fmt.Sprintf("%s/%d/%d", item.room, userID, expires))
}

func (s *Service) OpenInvite(token string, password *string, userID int64) (Admission, error) {
	item, err := s.invite(token)
	if err != nil {
		return Admission{}, err
	}
	if len(item.password) > 0 {
		if password == nil {
			return Admission{}, errForbidden
		}
		if !s.allowUnlock("invite:" + inviteDigest(token)) {
			return Admission{}, errTooManyAttempts
		}
		if len(*password) > 72 || bcrypt.CompareHashAndPassword(item.password, []byte(*password)) != nil {
			return Admission{}, errForbidden
		}
	}
	expires := time.Now().Add(5 * time.Minute).Unix()
	if item.expiresAt.Valid && item.expiresAt.Int64 < expires {
		expires = item.expiresAt.Int64
	}
	return Admission{Room: item.room, Ticket: fmt.Sprintf("%s.%d.%s", token, expires, item.sign(userID, expires))}, nil
}

func (s *Service) CheckAdmission(ticket, room string, userID int64) bool {
	if len(ticket) > 200 {
		return false
	}
	token, rest, ok := strings.Cut(ticket, ".")
	if !ok {
		return false
	}
	timePart, signature, ok := strings.Cut(rest, ".")
	if !ok {
		return false
	}
	expires, err := strconv.ParseInt(timePart, 10, 64)
	if err != nil || expires <= time.Now().Unix() {
		return false
	}
	item, err := s.invite(token)
	return err == nil && item.room == room && hmac.Equal([]byte(signature), []byte(item.sign(userID, expires)))
}

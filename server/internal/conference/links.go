package conference

import (
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

type Link struct {
	Token     string `json:"token"`
	ExpiresAt int64  `json:"expiresAt"`
}

type linkAccess struct {
	recordingID string
	secret      string
	hash        []byte
	expiresAt   int64
}

func (s *Service) Share(recordingID string, ownerID int64, password string, lifetime int64) (Link, error) {
	if lifetime < 60 || lifetime > int64((30*24*time.Hour)/time.Second) || len(password) > 72 {
		return Link{}, errInvalid
	}
	var hash []byte
	if password != "" {
		var err error
		hash, err = bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
		if err != nil {
			return Link{}, err
		}
	}
	link := Link{Token: token(), ExpiresAt: time.Now().Unix() + lifetime}
	res, err := s.db.Exec(`INSERT INTO conference_recording_links (token,recording_id,secret,password_hash,expires_at)
		SELECT $1,id,$2,$3,$4 FROM conference_recordings WHERE id=$5 AND owner_id=$6 AND finished_at IS NOT NULL AND duration_ms>0`,
		link.Token, token(), hash, link.ExpiresAt, recordingID, ownerID)
	if err != nil {
		return Link{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Link{}, sql.ErrNoRows
	}
	return link, nil
}

func (s *Service) link(token string) (linkAccess, error) {
	var l linkAccess
	err := s.db.QueryRow(`SELECT recording_id,secret,password_hash,expires_at FROM conference_recording_links
		WHERE token=$1 AND expires_at>$2`, token, time.Now().Unix()).Scan(&l.recordingID, &l.secret, &l.hash, &l.expiresAt)
	return l, err
}

func (l linkAccess) sign(expiration string) string {
	mac := hmac.New(sha256.New, []byte(l.secret))
	mac.Write([]byte(expiration))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (s *Service) Unlock(token, password string) (id, access string, err error) {
	l, err := s.link(token)
	if err != nil {
		return "", "", err
	}
	if len(l.hash) == 0 {
		return l.recordingID, "", nil
	}
	if !s.allowUnlock(token) {
		return "", "", errTooManyAttempts
	}
	if len(password) > 72 || bcrypt.CompareHashAndPassword(l.hash, []byte(password)) != nil {
		return "", "", errForbidden
	}
	expires := strconv.FormatInt(l.expiresAt, 10)
	return l.recordingID, expires + "." + l.sign(expires), nil
}

func (s *Service) Resolve(token, access string) (string, error) {
	l, err := s.link(token)
	if err != nil {
		return "", err
	}
	if len(l.hash) != 0 {
		expires, signature, ok := strings.Cut(access, ".")
		if !ok || expires != strconv.FormatInt(l.expiresAt, 10) || !hmac.Equal([]byte(signature), []byte(l.sign(expires))) {
			return "", errForbidden
		}
	}
	return l.recordingID, nil
}

// PublicGrant resolves the link in a POST body and moves the media credential
// to an HttpOnly cookie so access logs need no credential in the request URL.
func (s *Service) PublicGrant(token, password string) (id, grant string, expiresAt int64, err error) {
	id, access, err := s.Unlock(token, password)
	if err != nil {
		return "", "", 0, err
	}
	l, err := s.link(token)
	if err != nil || l.recordingID != id {
		return "", "", 0, sql.ErrNoRows
	}
	if access == "" {
		expiration := strconv.FormatInt(l.expiresAt, 10)
		access = expiration + "." + l.sign(expiration)
	}
	return id, token + "." + access, l.expiresAt, nil
}

func (s *Service) ResolvePublicGrant(grant string) (string, error) {
	token, access, ok := strings.Cut(grant, ".")
	if !ok || len(token) > 100 || len(access) > 100 {
		return "", errForbidden
	}
	l, err := s.link(token)
	if err != nil {
		return "", err
	}
	expires, signature, ok := strings.Cut(access, ".")
	if !ok || expires != strconv.FormatInt(l.expiresAt, 10) || !hmac.Equal([]byte(signature), []byte(l.sign(expires))) {
		return "", errForbidden
	}
	return l.recordingID, nil
}

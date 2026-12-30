package conference

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"p2pcalls/server/internal/storagequota"
)

// MaxChunkSize bounds a single upload request. A track is built by appending
// consecutive MediaRecorder chunks to one file, so the request limit is a
// chunk limit -- not a track limit. The track itself is capped by
// maxRecordingBytes below, because one source now lands in ONE file
// (a 2h screen share at 1.8 Mbit/s is ~1.6 GB, which used to be truncated at
// the old 128 MB per-track ceiling).
const MaxChunkSize = 16 * 1024 * 1024

// MaxTrackSize is the largest a single track file may reach. Kept as the
// per-session ceiling and the value the quota reserves against.
const MaxTrackSize = maxRecordingBytes
const MaxDuration = 2 * time.Hour
const uploadWindow = MaxDuration + 30*time.Minute
const heartbeatWindow = 3 * time.Minute
const stopGrace = 8 * time.Second
const stopUploadWindow = 3 * time.Minute
const maxRecordingBytes int64 = 4 * 1024 * 1024 * 1024
const maxRecordingTracks = 2048

var trackID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,80}$`)

type Recording struct {
	ID            string  `json:"id"`
	StartedAt     int64   `json:"startedAt"`
	DurationMS    int64   `json:"durationMs"`
	Tracks        []Track `json:"tracks,omitempty"`
	OwnerUsername string  `json:"ownerUsername,omitempty"`
	CanShare      bool    `json:"canShare,omitempty"`
}

type Track struct {
	DurationMS  int64  `json:"durationMs"`
	ID          string `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
	Kind        string `json:"kind"`
	OffsetMS    int64  `json:"offsetMs"`
	MIME        string `json:"mime"`
}

type RecordingMember struct {
	ID          int64
	DisplayName string
}

type RecordingScope struct {
	Session        string
	CreatorSession string
	Rights         Permissions
	Members        []RecordingMember
}

var ErrRecordingPermission = errForbidden

// Older recordings did not track attendance per session. Limit those grants
// to accounts whose first recorded visit preceded the end of the recording.
const recordingAccess = `(
	EXISTS(SELECT 1 FROM conference_recording_access ma WHERE ma.recording_id=r.id AND ma.user_id=@access)
	OR (r.session_id IS NULL AND EXISTS(SELECT 1 FROM conference_attendees a
		WHERE a.room_code=r.room_code AND a.user_id=@access AND a.joined_at<=r.finished_at))
)`

func recordingAccessAt(param string) string {
	return strings.ReplaceAll(recordingAccess, "@access", param)
}

func (s *Service) recordings(room string, userID int64) ([]Recording, error) {
	rows, err := s.db.Query(`SELECT id, started_at, duration_ms, COALESCE(owner_id=$2,FALSE) FROM conference_recordings r
		WHERE room_code=$1 AND finished_at IS NOT NULL AND duration_ms > 0 AND `+recordingAccessAt("$2")+`
		ORDER BY started_at DESC`, room, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]Recording, 0)
	for rows.Next() {
		var item Recording
		if err := rows.Scan(&item.ID, &item.StartedAt, &item.DurationMS, &item.CanShare); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

type recordingStatus struct {
	Active       bool `json:"active"`
	CanRecord    bool `json:"canRecord"`
	CanStop      bool `json:"canStop"`
	ShouldFinish bool `json:"shouldFinish"`
}

func (s *Service) status(room string, id int64, scope RecordingScope) (recordingStatus, error) {
	status := recordingStatus{CanRecord: scope.Rights&StartRecording != 0, CanStop: scope.Rights&StopRecording != 0}
	var owner sql.NullInt64
	var stop bool
	err := s.db.QueryRow(`SELECT owner_id,stop_requested_at IS NOT NULL AND creator_session=$5 FROM conference_recordings
		WHERE room_code=$1 AND finished_at IS NULL AND heartbeat_at>$2 AND started_at>$3 AND session_id=$4
		AND (stop_requested_at IS NULL OR stop_requested_at>$6)
		ORDER BY started_at DESC LIMIT 1`, room, time.Now().Add(-heartbeatWindow).Unix(),
		time.Now().Add(-uploadWindow).Unix(), scope.Session, scope.CreatorSession,
		time.Now().Add(-stopUploadWindow).Unix()).Scan(&owner, &stop)
	if errors.Is(err, sql.ErrNoRows) {
		return status, nil
	}
	status.Active = err == nil
	status.ShouldFinish = stop && owner.Valid && owner.Int64 == id
	return status, err
}

func (s *Service) requestStop(room, session string) error {
	now := time.Now()
	result, err := s.db.Exec(`UPDATE conference_recordings SET stop_requested_at=COALESCE(stop_requested_at,$1)
		WHERE room_code=$2 AND finished_at IS NULL AND heartbeat_at>$3 AND started_at>$4 AND session_id=$5`,
		now.Unix(), room, now.Add(-heartbeatWindow).Unix(), now.Add(-uploadWindow).Unix(), session)
	if err != nil {
		return err
	}
	if count, err := result.RowsAffected(); err != nil || count == 0 {
		return errConflict
	}
	return nil
}

func (s *Service) Start(room string, ownerID int64, scope RecordingScope) (Recording, error) {
	_, release, err := s.quota.Reserve(ownerID, 1, true)
	if err != nil {
		return Recording{}, err
	}
	release()
	tx, err := s.db.Begin()
	if err != nil {
		return Recording{}, err
	}
	defer tx.Rollback()
	// Serialize simultaneous starts in the same conference.
	if _, err := tx.Exec(`UPDATE conference_history SET last_joined_at=last_joined_at WHERE room_code=$1`, room); err != nil {
		return Recording{}, err
	}
	now := time.Now()
	item := Recording{ID: token(), StartedAt: now.Unix()}
	res, err := tx.Exec(`INSERT INTO conference_recordings (id, room_code, owner_id, started_at, heartbeat_at, session_id, creator_session)
		SELECT $1, room_code, user_id, $2, $2, $7, $9 FROM conference_attendees a WHERE room_code=$3 AND user_id=$4
		AND NOT EXISTS (SELECT 1 FROM conference_recordings r WHERE r.room_code=a.room_code
			AND r.finished_at IS NULL AND r.heartbeat_at>$5 AND r.started_at>$6 AND r.session_id=$8
			AND (r.stop_requested_at IS NULL OR r.stop_requested_at>$10))`,
		item.ID, item.StartedAt, room, ownerID, now.Add(-heartbeatWindow).Unix(), now.Add(-uploadWindow).Unix(),
		scope.Session, scope.Session, scope.CreatorSession, now.Add(-stopUploadWindow).Unix())
	if err != nil {
		return Recording{}, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return Recording{}, errConflict
	}
	for _, member := range scope.Members {
		if _, err := tx.Exec(`INSERT INTO conference_recording_access(recording_id,user_id,display_name) VALUES($1,$2,$3)`,
			item.ID, member.ID, member.DisplayName); err != nil {
			return Recording{}, err
		}
	}
	return item, tx.Commit()
}

func (s *Service) AddRecordingMember(room, session string, userID int64, name string) error {
	now := time.Now()
	_, err := s.db.Exec(`INSERT INTO conference_recording_access(recording_id,user_id,display_name)
		SELECT id,$1,$2 FROM conference_recordings WHERE room_code=$3 AND session_id=$4 AND finished_at IS NULL
		AND heartbeat_at>$5 AND started_at>$6 AND stop_requested_at IS NULL
		ON CONFLICT(recording_id,user_id) DO NOTHING`,
		userID, name, room, session, now.Add(-heartbeatWindow).Unix(), now.Add(-uploadWindow).Unix())
	return err
}

func (s *Service) Heartbeat(id string, ownerID int64, creator string) error {
	_, err := s.db.Exec(`UPDATE conference_recordings SET heartbeat_at=$1
		WHERE id=$2 AND owner_id=$3 AND finished_at IS NULL AND started_at>$4 AND creator_session=$5
		AND stop_requested_at IS NULL`,
		time.Now().Unix(), id, ownerID, time.Now().Add(-uploadWindow).Unix(), creator)
	return err
}

func (s *Service) uploadPerson(recordingID string, ownerID int64, creator, username string, endMS int64) (string, error) {
	var name string
	now := time.Now()
	err := s.db.QueryRow(`SELECT a.display_name FROM conference_recordings r
		JOIN conference_recording_access a ON a.recording_id=r.id JOIN users u ON u.id=a.user_id
		WHERE r.id=$1 AND r.owner_id=$2 AND r.finished_at IS NULL AND r.started_at>$3 AND u.username=$4 AND r.creator_session=$5
		AND (r.stop_requested_at IS NULL OR (r.stop_requested_at>$6 AND (r.stop_requested_at-r.started_at)*1000+$7>=$8))`,
		recordingID, ownerID, now.Add(-uploadWindow).Unix(), username, creator, now.Add(-stopUploadWindow).Unix(), stopGrace.Milliseconds(), endMS).Scan(&name)
	return name, err
}

// Upload appends one MediaRecorder chunk to the track's single file. The
// client keeps one track ID per source for the whole recording and sends
// chunks in order with a monotonic Seq, so a retried request must not append
// twice -- Seq below the stored count is treated as an already-saved retry.
func (s *Service) Upload(recordingID string, ownerID int64, creator string, track Track, seq int64, body io.Reader, contentLength int64) error {
	if !trackID.MatchString(track.ID) || seq < 0 || track.OffsetMS < 0 || track.OffsetMS >= MaxDuration.Milliseconds() ||
		track.DurationMS < 1 || track.DurationMS > MaxDuration.Milliseconds()-track.OffsetMS {
		return errInvalid
	}
	switch track.Kind {
	case "audio":
		if track.MIME != "audio/webm" && track.MIME != "audio/mp4" {
			return errInvalid
		}
	case "broadcast":
		if track.MIME != "video/webm" && track.MIME != "video/mp4" && track.MIME != "audio/webm" && track.MIME != "audio/mp4" {
			return errInvalid
		}
	case "camera", "screen":
		if track.MIME != "video/webm" && track.MIME != "video/mp4" {
			return errInvalid
		}
	default:
		return errInvalid
	}
	endMS := track.OffsetMS + track.DurationMS
	name, err := s.uploadPerson(recordingID, ownerID, creator, track.Username, endMS)
	if err != nil {
		return err
	}
	select {
	case s.uploads <- struct{}{}:
		defer func() { <-s.uploads }()
	default:
		return errTooManyAttempts
	}
	if contentLength > MaxChunkSize {
		return errInvalid
	}
	// A chunked request may arrive without Content-Length; reserve the chunk
	// ceiling in that case and clamp the copy to it.
	requested := contentLength
	if requested <= 0 {
		requested = MaxChunkSize
	}
	granted, release, err := s.quota.Reserve(ownerID, requested, contentLength > 0)
	if err != nil {
		return err
	}
	defer release()

	var fileKey string
	var existingSize, storedSeq int64
	err = s.db.QueryRow(`SELECT file_key,size_bytes,chunks FROM conference_recording_tracks
		WHERE recording_id=$1 AND id=$2`, recordingID, track.ID).Scan(&fileKey, &existingSize, &storedSeq)
	fresh := errors.Is(err, sql.ErrNoRows)
	if err != nil && !fresh {
		return err
	}
	if !fresh && seq < storedSeq {
		// Retried chunk: already appended, nothing to write.
		return nil
	}
	if !fresh && seq != storedSeq {
		return errInvalid
	}
	if existingSize+contentLength > MaxTrackSize {
		return errRecordingLimit
	}
	if fresh {
		fileKey = token()
	}
	path := filepath.Join(s.dir, fileKey)
	flags := os.O_CREATE | os.O_WRONLY
	if fresh {
		flags |= os.O_EXCL
	} else {
		flags |= os.O_APPEND
	}
	f, err := os.OpenFile(path, flags, 0600)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(body, granted+1))
	closeErr := f.Close()
	if err != nil {
		if fresh {
			_ = os.Remove(path)
		}
		if n > 0 && !fresh {
			// Truncate a partial append so the file stays a valid prefix.
			if tf, terr := os.OpenFile(path, os.O_WRONLY, 0600); terr == nil {
				_ = tf.Truncate(existingSize)
				_ = tf.Close()
			}
		}
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if n > granted && granted < contentLength {
		return storagequota.ErrExceeded
	}
	if n == 0 || n > granted {
		return errInvalid
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now()
	res, err := tx.Exec(`UPDATE conference_recordings SET heartbeat_at=heartbeat_at
		WHERE id=$1 AND owner_id=$2 AND creator_session=$3 AND finished_at IS NULL AND started_at>$4
		AND (stop_requested_at IS NULL OR (stop_requested_at>$5 AND (stop_requested_at-started_at)*1000+$6>=$7))`,
		recordingID, ownerID, creator, now.Add(-uploadWindow).Unix(), now.Add(-stopUploadWindow).Unix(), stopGrace.Milliseconds(), endMS)
	if err != nil {
		return err
	}
	if rows, err := res.RowsAffected(); err != nil || rows != 1 {
		return errForbidden
	}
	if fresh {
		var count, size int64
		if err := tx.QueryRow(`SELECT COUNT(*),COALESCE(SUM(size_bytes),0)
			FROM conference_recording_tracks WHERE recording_id=$1`, recordingID).Scan(&count, &size); err != nil {
			return err
		}
		if count >= maxRecordingTracks || size+n > maxRecordingBytes {
			return errRecordingLimit
		}
		_, err = tx.Exec(`INSERT INTO conference_recording_tracks
			(recording_id,id,file_key,username,display_name,kind,offset_ms,duration_ms,mime_type,size_bytes,chunks)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,1)`, recordingID, track.ID, fileKey, track.Username, name, track.Kind,
			track.OffsetMS, track.DurationMS, track.MIME, n)
	} else {
		// offset stays at the first chunk's start; duration grows to the end
		// of the latest chunk, in case a chunk arrived out of order in time.
		_, err = tx.Exec(`UPDATE conference_recording_tracks
			SET size_bytes=size_bytes+$3, chunks=chunks+1, duration_ms=MAX(duration_ms,$4)
			WHERE recording_id=$1 AND id=$2`, recordingID, track.ID, n, track.DurationMS)
	}
	if err != nil {
		if fresh {
			_ = os.Remove(path)
		}
		return err
	}
	return tx.Commit()
}

func (s *Service) Finish(id string, ownerID int64, creator string, durationMS int64) error {
	if durationMS < 1 || durationMS > MaxDuration.Milliseconds() {
		return errInvalid
	}
	now := time.Now()
	res, err := s.db.Exec(`UPDATE conference_recordings SET finished_at=$1, duration_ms=$2
		WHERE id=$3 AND owner_id=$4 AND finished_at IS NULL AND started_at>$5 AND creator_session=$6
		AND (stop_requested_at IS NULL OR (stop_requested_at>$7 AND (stop_requested_at-started_at)*1000+$8>=$2))
		AND EXISTS (SELECT 1 FROM conference_recording_tracks WHERE recording_id=$3)`,
		now.Unix(), durationMS, id, ownerID, now.Add(-uploadWindow).Unix(), creator, now.Add(-stopUploadWindow).Unix(), stopGrace.Milliseconds())
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return s.db.QueryRow(`SELECT 1 FROM conference_recordings WHERE id=$1 AND owner_id=$2 AND duration_ms>0 AND finished_at IS NOT NULL AND creator_session=$3`,
			id, ownerID, creator).Scan(new(int))
	}
	return nil
}

func (s *Service) Cancel(id string, ownerID int64, creator string) error {
	// Mark the recording closed first so concurrent uploads cannot add files after collection.
	res, err := s.db.Exec(`UPDATE conference_recordings SET finished_at=COALESCE(finished_at,$1)
		WHERE id=$2 AND owner_id=$3 AND duration_ms=0 AND creator_session=$4`, time.Now().Unix(), id, ownerID, creator)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return s.deleteIncomplete(id)
}

func (s *Service) DeleteSaved(id string, ownerID int64) error {
	result, err := s.db.Exec(`UPDATE conference_recordings SET duration_ms=0
		WHERE id=$1 AND owner_id=$2 AND finished_at IS NOT NULL AND duration_ms>0`, id, ownerID)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return sql.ErrNoRows
	}
	return s.deleteIncomplete(id)
}

func (s *Service) UseQuota(quota *storagequota.Quota) error {
	rows, err := s.db.Query(`SELECT file_key FROM conference_recording_tracks WHERE size_bytes=0`)
	if err != nil {
		return err
	}
	var keys []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			rows.Close()
			return err
		}
		keys = append(keys, key)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, key := range keys {
		info, err := os.Stat(filepath.Join(s.dir, key))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if _, err := s.db.Exec(`UPDATE conference_recording_tracks SET size_bytes=$1 WHERE file_key=$2 AND size_bytes=0`, info.Size(), key); err != nil {
			return err
		}
	}
	s.quota = quota
	return nil
}

func (s *Service) deleteIncomplete(id string) error {
	rows, err := s.db.Query(`SELECT file_key FROM conference_recording_tracks WHERE recording_id=$1`, id)
	if err != nil {
		return err
	}
	var keys []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			rows.Close()
			return err
		}
		keys = append(keys, key)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, key := range keys {
		if err := os.Remove(filepath.Join(s.dir, key)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	_, err = s.db.Exec(`DELETE FROM conference_recordings WHERE id=$1 AND duration_ms=0`, id)
	return err
}

func (s *Service) StartCleanup(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(30 * time.Minute)
		defer ticker.Stop()
		for {
			if err := s.cleanup(); err != nil {
				slog.Warn("clean incomplete recordings", "error", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

func (s *Service) cleanup() error {
	rows, err := s.db.Query(`SELECT id FROM conference_recordings WHERE duration_ms=0 AND started_at<=$1`,
		time.Now().Add(-uploadWindow).Unix())
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := s.deleteIncomplete(id); err != nil {
			return err
		}
	}
	if _, err = s.db.Exec(`DELETE FROM conference_recording_links WHERE expires_at<=$1`, time.Now().Unix()); err != nil {
		return err
	}
	_, err = s.db.Exec(`DELETE FROM conference_invites WHERE expires_at<=$1`, time.Now().Unix())
	return err
}

// ImportLocal creates a server-side recording from a locally captured one.
//
// The rows are inserted in the same shape the live recorder produces
// (`finished_at IS NULL`), so tracks upload through the ordinary Upload path
// and the client then calls Finish. started_at is the import time because the
// upload window checks rely on it; the original capture time is kept in
// source_started_at for display and chat alignment.
func (s *Service) ImportLocal(room string, ownerID int64, creator, title string, sourceStartedAt int64) (Recording, error) {
	title, ok := NormalizeTitle(title)
	if !ok {
		return Recording{}, errInvalid
	}
	var known bool
	if err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM conference_history WHERE room_code=$1)`, room).Scan(&known); err != nil {
		return Recording{}, err
	}
	if !known {
		return Recording{}, errForbidden
	}
	now := time.Now()
	item := Recording{ID: token(), StartedAt: sourceStartedAt}
	if item.StartedAt <= 0 {
		item.StartedAt = now.Unix()
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Recording{}, err
	}
	defer tx.Rollback()
	// session_id stays NULL on purpose: imported recordings have no live room
	// session, and the access rule for old recordings keys on that.
	if _, err := tx.Exec(`INSERT INTO conference_recordings
		(id,room_code,owner_id,started_at,heartbeat_at,creator_session,source_started_at)
		VALUES($1,$2,$3,$4,$4,$5,$6)`,
		item.ID, room, ownerID, now.Unix(), creator, item.StartedAt); err != nil {
		return Recording{}, err
	}
	if _, err := tx.Exec(`INSERT INTO conference_recording_access(recording_id,user_id,display_name)
		VALUES($1,$2,(SELECT display_name FROM users WHERE id=$2))`, item.ID, ownerID); err != nil {
		return Recording{}, err
	}
	if err := tx.Commit(); err != nil {
		return Recording{}, err
	}
	return item, nil
}

func (s *Service) Recording(id string, userID int64) (Recording, string, error) {
	var item Recording
	var name, roomCode string
	result := s.db.QueryRow(`SELECT r.id,COALESCE(NULLIF(r.source_started_at,0),r.started_at),r.duration_ms,
		COALESCE(NULLIF(h.title,''),c.title,'Конференция ' || r.room_code),COALESCE(u.username,''),r.room_code
		FROM conference_recordings r
		JOIN conference_history h ON h.room_code=r.room_code
		LEFT JOIN chats c ON c.conference_room_code=r.room_code AND c.type='conference' LEFT JOIN users u ON u.id=r.owner_id
		WHERE r.id=$1 AND r.finished_at IS NOT NULL AND r.duration_ms > 0
		AND ($2=0 OR `+recordingAccessAt("$3")+`)`, id, userID, userID)
	if err := result.Scan(&item.ID, &item.StartedAt, &item.DurationMS, &name, &item.OwnerUsername, &roomCode); err != nil {
		return Recording{}, "", err
	}
	if userID == 0 && strings.Contains(strings.ToUpper(name), roomCode) {
		name = "Запись конференции"
	}
	rows, err := s.db.Query(`SELECT id,username,display_name,kind,offset_ms,duration_ms,mime_type FROM conference_recording_tracks
		WHERE recording_id=$1 ORDER BY offset_ms,id`, id)
	if err != nil {
		return Recording{}, "", err
	}
	defer rows.Close()
	item.Tracks = make([]Track, 0)
	for rows.Next() {
		var t Track
		if err := rows.Scan(&t.ID, &t.Username, &t.DisplayName, &t.Kind, &t.OffsetMS, &t.DurationMS, &t.MIME); err != nil {
			return Recording{}, "", err
		}
		item.Tracks = append(item.Tracks, t)
	}
	return item, name, rows.Err()
}

func (s *Service) OpenTrack(id, trackID string, userID int64) (*os.File, string, error) {
	var key, mime string
	err := s.db.QueryRow(`SELECT t.file_key,t.mime_type FROM conference_recording_tracks t
		JOIN conference_recordings r ON r.id=t.recording_id WHERE r.id=$1 AND t.id=$2 AND r.finished_at IS NOT NULL AND r.duration_ms>0
		AND ($3=0 OR `+recordingAccessAt("$4")+`)`,
		id, trackID, userID, userID).Scan(&key, &mime)
	if err != nil {
		return nil, "", err
	}
	f, err := os.Open(filepath.Join(s.dir, key))
	return f, mime, err
}

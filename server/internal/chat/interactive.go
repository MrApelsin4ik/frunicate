package chat

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"p2pcalls/server/internal/auth"
)

var errInteractiveForbidden = errors.New("Изменение недоступно для этого сообщения")

type interaction struct {
	Kind         string `json:"kind"`
	AllowAdd     bool   `json:"allowAdd"`
	ClaimedAdds  []int  `json:"claimedAdds,omitempty"`
	AllowOthers  bool   `json:"allowOthers"`
	AllowForward bool   `json:"allowForward"`
	Anonymous    bool   `json:"anonymous"`
	Multiple     bool   `json:"multiple"`
	Keys         []int  `json:"keys"`
	Source       int64  `json:"source,omitempty"`
	Forwarded    bool   `json:"forwarded"`
	CanAct       bool   `json:"canAct"`
	owner        int64
}

func cloudInteraction(text string, supplied *interaction) *interaction {
	var e struct {
		Type         string
		Inner        string
		Options      []string
		Items        []string
		AllowOthers  *bool
		AllowAdd     bool
		AllowForward bool
		Anonymous    bool
		Multiple     bool
		Keys         []int
	}
	if json.Unmarshal([]byte(text), &e) != nil {
		return nil
	}
	if e.Type == "forward" {
		if e.Inner == "" {
			return nil
		}
		result := cloudInteraction(e.Inner, nil)
		if result != nil && !result.Forwarded {
			result.Forwarded = true
			if supplied != nil {
				result.Source = supplied.Source
			}
			return result
		}
		return nil
	}
	var count int
	switch e.Type {
	case "poll":
		count = len(e.Options)
	case "checklist":
		count = len(e.Items)
	default:
		return nil
	}
	result := &interaction{Kind: e.Type, AllowAdd: e.AllowAdd, AllowOthers: e.AllowOthers == nil || *e.AllowOthers,
		AllowForward: e.AllowForward, Anonymous: e.Anonymous, Multiple: e.Multiple, Keys: e.Keys}
	if supplied != nil {
		result.ClaimedAdds = supplied.ClaimedAdds
	}

	if len(result.Keys) != count {
		result.Keys = make([]int, count)
		for i := range result.Keys {
			result.Keys[i] = i
		}
	}
	return result
}

func (i *interaction) valid() bool {
	if i == nil {
		return true
	}
	limit, minimum := 30, 1
	switch i.Kind {
	case "poll":
		limit, minimum = 10, 2
		i.AllowAdd = false
	case "checklist":
		i.Anonymous, i.Multiple = false, false
	default:
		return false
	}
	if len(i.Keys) < minimum || len(i.Keys) > limit || i.Source < 0 {
		return false
	}
	seen := make(map[int]bool)
	for _, index := range i.Keys {
		if index < 0 || index > 2147483647 || seen[index] {
			return false
		}
		seen[index] = true
	}
	i.AllowForward = i.AllowOthers && i.AllowForward
	return true
}

const interactionColumns = `i.kind,i.allow_others,i.allow_add,i.allow_forward,i.anonymous,i.multiple,i.item_keys,i.forwarded,
	COALESCE(i.root_id,0),m.sender_id`

type interactionReader interface {
	QueryRow(string, ...any) *sql.Row
}

func loadInteraction(db interactionReader, id int64) (*interaction, error) {
	row := db.QueryRow(`SELECT `+interactionColumns+` FROM interactive_messages i
		JOIN messages m ON m.id=i.message_id WHERE i.message_id=$1 AND m.deleted_at IS NULL`, id)
	item, err := scanInteraction(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return item, err
}

func scanInteraction(row interface{ Scan(...any) error }) (*interaction, error) {
	var i interaction
	var keys string
	err := row.Scan(&i.Kind, &i.AllowOthers, &i.AllowAdd, &i.AllowForward, &i.Anonymous, &i.Multiple, &keys, &i.Forwarded, &i.Source, &i.owner)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(keys), &i.Keys); err != nil {
		return nil, err
	}
	return &i, nil
}

func saveInteraction(tx *sql.Tx, id int64, owner int64, next *interaction, edit bool) (*interaction, error) {
	if !next.valid() {
		return nil, errInteractiveForbidden
	}
	var prev *interaction
	if edit {
		var err error
		prev, err = loadInteraction(tx, id)
		if err != nil {
			return nil, err
		}
	}
	if next == nil {
		if prev == nil {
			return nil, nil
		}
		return nil, errInteractiveForbidden
	}
	next.owner = owner
	if edit && (next.Forwarded || prev != nil && (prev.Forwarded || prev.Kind != next.Kind)) {
		return nil, errInteractiveForbidden
	}
	if prev != nil && prev.Anonymous && !next.Anonymous {
		var votes bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM message_poll_votes WHERE message_id=$1)`, id).Scan(&votes); err != nil {
			return nil, err
		}
		if votes {
			return nil, errInteractiveForbidden
		}
	}

	if next.Forwarded {
		source := next.Source
		next.Source = 0
		next.AllowOthers, next.AllowForward, next.AllowAdd = false, false, false
		if source > 0 {
			var readable bool
			err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM messages m JOIN chat_members c ON c.chat_id=m.chat_id
				WHERE m.id=$1 AND m.deleted_at IS NULL AND c.user_id=$2 AND NOT EXISTS
				(SELECT 1 FROM message_view_once v WHERE v.message_id=m.id))`, source, owner).Scan(&readable)
			if err != nil {
				return nil, err
			}
			if !readable {
				return nil, errInteractiveForbidden
			}
			original, err := loadInteraction(tx, source)
			if err != nil {
				return nil, err
			}
			if original != nil && original.Kind == next.Kind {
				next.Anonymous, next.Multiple = original.Anonymous, original.Multiple
				if original.Kind == "checklist" && !original.Forwarded {
					added, err := loadChecklistAdditionKeys(tx, source)
					if err != nil {
						return nil, err
					}
					original.Keys = append(original.Keys, added...)
				}
				if len(next.Keys) == len(original.Keys) {
					next.Keys = original.Keys
					next.Source = source
					if original.Forwarded {
						next.Source = original.Source
					}
				}
			}
		}
	}
	if edit && next.Kind == "checklist" {
		if len(next.ClaimedAdds) > 30 {
			return nil, errInteractiveForbidden
		}
		for _, key := range next.ClaimedAdds {
			if _, err := tx.Exec(`DELETE FROM checklist_additions WHERE message_id=$1 AND item_key=$2`, id, key); err != nil {
				return nil, err
			}
		}
		added, err := loadChecklistAdditionKeys(tx, id)
		if err != nil {
			return nil, err
		}
		if len(added)+len(next.Keys) > 30 {
			return nil, errInteractiveForbidden
		}
	}
	next.ClaimedAdds = nil
	keys, err := json.Marshal(next.Keys)
	if err != nil {
		return nil, err
	}
	_, err = tx.Exec(`INSERT INTO interactive_messages(message_id,root_id,forwarded,kind,allow_others,allow_add,allow_forward,anonymous,multiple,item_keys)
		VALUES($1,NULLIF(CAST($2 AS BIGINT),0),CASE WHEN $3 THEN 1 ELSE 0 END,$4,
		CASE WHEN $5 THEN 1 ELSE 0 END,CASE WHEN $6 THEN 1 ELSE 0 END,CASE WHEN $7 THEN 1 ELSE 0 END,
		CASE WHEN $8 THEN 1 ELSE 0 END,CASE WHEN $9 THEN 1 ELSE 0 END,$10) ON CONFLICT(message_id) DO UPDATE SET
		allow_others=excluded.allow_others,allow_add=excluded.allow_add,allow_forward=excluded.allow_forward,anonymous=excluded.anonymous,
		multiple=excluded.multiple,item_keys=excluded.item_keys`, id, next.Source, next.Forwarded, next.Kind,
		next.AllowOthers, next.AllowAdd, next.AllowForward, next.Anonymous, next.Multiple, string(keys))
	if err != nil {
		return nil, err
	}
	return next, nil
}

// Reads the authoritative permission at the root while applying the
// position-to-item-key mapping for this particular message.
func interactionAccess(db interactionStore, id int64, p *interaction, self int64) (*interaction, int64, error) {
	if p == nil {
		return nil, id, nil
	}
	view := *p
	view.CanAct = !p.Forwarded && (p.AllowOthers || p.owner == self)
	if !p.Forwarded {
		if p.Kind == "checklist" {
			added, err := loadChecklistAdditionKeys(db, id)
			if err != nil {
				return nil, 0, err
			}
			view.Keys = append(slices.Clone(p.Keys), added...)
		}
		return &view, id, nil
	}
	view.CanAct = false
	if p.Source == 0 {
		return &view, 0, nil
	}
	root, err := loadInteraction(db, p.Source)
	if err != nil {
		return nil, 0, err
	}
	if root == nil || root.Kind != p.Kind {
		return &view, 0, nil
	}
	view.Anonymous = root.Anonymous
	view.Multiple = root.Multiple
	view.AllowForward = root.AllowForward
	view.CanAct = root.AllowForward && root.AllowOthers
	if !view.CanAct {
		return &view, 0, nil
	}
	return &view, p.Source, nil
}

type interactionPerson struct {
	Username string `json:"username"`
	Name     string `json:"name"`
	Avatar   string `json:"avatar,omitempty"`
}

type pollOptionView struct {
	OptionIndex int                 `json:"optionIndex"`
	Usernames   []string            `json:"usernames"`
	People      []interactionPerson `json:"people,omitempty"`
	Count       int                 `json:"count"`
	Self        bool                `json:"self"`
}

type checklistItemView struct {
	ItemIndex int               `json:"itemIndex"`
	CheckedBy string            `json:"checkedBy"`
	Person    interactionPerson `json:"person"`
}

func loadMessageInteractions(db *sql.DB, ids string) (map[int64]*interaction, error) {
	rows, err := db.Query(`SELECT i.message_id,`+interactionColumns+` FROM interactive_messages i JOIN messages m ON m.id=i.message_id WHERE m.id IN (SELECT CAST(value AS BIGINT) FROM `+jsonIDRows(db, "$1")+`)`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	policies := make(map[int64]*interaction)
	for rows.Next() {
		var id int64
		var p interaction
		var raw string
		if err := rows.Scan(&id, &p.Kind, &p.AllowOthers, &p.AllowAdd, &p.AllowForward, &p.Anonymous, &p.Multiple, &raw, &p.Forwarded, &p.Source, &p.owner); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &p.Keys); err != nil {
			return nil, err
		}
		policies[id] = &p
	}
	return policies, rows.Err()
}

func (h *Handlers) attachInteractionState(view map[string]any, self *auth.User, p *interaction,
	votes []PollVote, states []ChecklistState, people map[int64]interactionPerson) {
	if p != nil {
		policy := *p
		policy.Source = 0
		view["interaction"] = &policy
	}
	if len(votes) == 0 && len(states) == 0 {
		return
	}
	person := func(id int64) interactionPerson {
		if cached, ok := people[id]; ok {
			return cached
		}
		user, err := h.auth.GetUserByID(id)
		if err != nil || user == nil {
			return interactionPerson{}
		}
		v := interactionPerson{Username: user.Username, Name: user.DisplayName, Avatar: user.Avatar}
		people[id] = v
		return v
	}
	position := func(key int) int {
		if p == nil {
			return key
		}
		return slices.Index(p.Keys, key)
	}
	byOption := make(map[int]*pollOptionView)
	voters := make(map[int64]struct{})
	for _, vote := range votes {
		index := position(vote.OptionIndex)
		if index < 0 {
			continue
		}
		entry := byOption[index]
		if entry == nil {
			entry = &pollOptionView{OptionIndex: index, Usernames: []string{}}
			byOption[index] = entry
		}
		voters[vote.UserID] = struct{}{}
		entry.Count++
		entry.Self = entry.Self || vote.UserID == self.ID
		if p == nil || !p.Anonymous {
			if by := person(vote.UserID); by.Username != "" {
				entry.Usernames = append(entry.Usernames, by.Username)
				entry.People = append(entry.People, by)
			}
		}
	}
	if len(byOption) > 0 {
		entries := make([]*pollOptionView, 0, len(byOption))
		for _, entry := range byOption {
			entries = append(entries, entry)
		}
		view["pollVotes"] = entries
		view["pollVoterCount"] = len(voters)
	}
	if len(states) > 0 {
		entries := make([]checklistItemView, 0, len(states))
		for _, state := range states {
			index := position(state.ItemIndex)
			if index < 0 {
				continue
			}
			if by := person(state.CheckedByUserID); by.Username != "" {
				entries = append(entries, checklistItemView{ItemIndex: index, CheckedBy: by.Username, Person: by})
			}
		}
		view["checklistState"] = entries
	}
}

func (s *Service) toggleInteraction(chatID, messageID, userID int64, legacy *interaction, kind string, position int, requestMultiple bool) (bool, int64, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, 0, err
	}
	defer tx.Rollback()
	var authorized bool
	err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM messages m JOIN chat_members cm ON cm.chat_id=m.chat_id
		WHERE m.id=$1 AND m.chat_id=$2 AND cm.user_id=$3 AND m.deleted_at IS NULL
		AND NOT EXISTS(SELECT 1 FROM message_view_once v WHERE v.message_id=m.id))`, messageID, chatID, userID).Scan(&authorized)
	if err != nil {
		return false, 0, err
	}
	if !authorized {
		return false, 0, errInteractiveForbidden
	}
	p, err := loadInteraction(tx, messageID)
	if err != nil {
		return false, 0, err
	}
	if p == nil {
		p = legacy
	}
	access, root, err := interactionAccess(tx, messageID, p, userID)
	if err != nil {
		return false, 0, err
	}
	key, multiple := position, requestMultiple
	if access != nil {
		if access.Kind != kind || !access.CanAct || position >= len(access.Keys) {
			return false, 0, errInteractiveForbidden
		}
		key, multiple = access.Keys[position], access.Multiple
		if access.Forwarded {
			original, err := loadInteraction(tx, root)
			if err != nil {
				return false, 0, err
			}
			if original == nil {
				return false, 0, errInteractiveForbidden
			}
			keys := original.Keys
			if original.Kind == "checklist" {
				added, err := loadChecklistAdditionKeys(tx, root)
				if err != nil {
					return false, 0, err
				}
				keys = append(slices.Clone(keys), added...)
			}
			if !slices.Contains(keys, key) {
				return false, 0, errInteractiveForbidden
			}
		}
	}
	var res sql.Result
	if kind == "poll" {
		res, err = tx.Exec(`DELETE FROM message_poll_votes WHERE message_id=$1 AND user_id=$2 AND option_index=$3`, root, userID, key)
	} else {
		res, err = tx.Exec(`DELETE FROM message_checklist_state WHERE message_id=$1 AND item_index=$2`, root, key)
	}
	if err != nil {
		return false, 0, err
	}
	deleted, err := res.RowsAffected()
	if err != nil {
		return false, 0, err
	}
	if deleted > 0 {
		return false, root, tx.Commit()
	}
	now := time.Now().Unix()
	if kind == "poll" {
		if !multiple {
			if _, err = tx.Exec(`DELETE FROM message_poll_votes WHERE message_id=$1 AND user_id=$2`, root, userID); err != nil {
				return false, 0, err
			}
		}
		_, err = tx.Exec(`INSERT INTO message_poll_votes(message_id,user_id,option_index,created_at) VALUES($1,$2,$3,$4)`, root, userID, key, now)
	} else {
		_, err = tx.Exec(`INSERT INTO message_checklist_state(message_id,item_index,checked_by_user_id,checked_at) VALUES($1,$2,$3,$4)`, root, key, userID, now)
	}
	if err != nil {
		return false, 0, err
	}
	return true, root, tx.Commit()
}

func (h *Handlers) publishInteraction(root int64, kind string) {
	rows, err := h.chat.db.Query(`SELECT m.id,c.chat_id,u.username FROM messages m JOIN chat_members c ON c.chat_id=m.chat_id
		JOIN users u ON u.id=c.user_id LEFT JOIN interactive_messages i ON i.message_id=m.id
		WHERE m.id=$1 OR i.root_id=$2`, root, root)
	if err != nil {
		return
	}
	defer rows.Close()
	event := "chat-checklist-changed"
	if kind == "poll" {
		event = "chat-poll-vote-changed"
	}
	for rows.Next() {
		var chatID, messageID int64
		var username string
		if rows.Scan(&messageID, &chatID, &username) == nil {
			h.presence.Push(username, map[string]any{"type": event, "chatId": chatID, "messageId": messageID})
		}
	}
}

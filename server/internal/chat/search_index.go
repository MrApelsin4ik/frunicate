package chat

import (
	"context"
	"database/sql"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
)

const cloudSearchTypes = "('direct_cloud', 'group', 'channel', 'conference', 'saved', 'service')"

type indexedMessage struct {
	hit        messageSearchHit
	normalized string
}

type messageIndex struct {
	sync.Mutex
	ready    bool
	revision int64
	messages map[int64]indexedMessage
	postings map[string]map[int64]struct{}
	// gapSeq/gapAt track a hole in the change log. message_search_changes gets
	// its seq from an IDENTITY at INSERT time, i.e. before the transaction
	// commits, so with more than one DB connection a later seq can become
	// visible before an earlier one. Advancing the watermark to MAX(seq) would
	// then skip the still-in-flight row and that message would never be
	// indexed. The watermark therefore only moves across a contiguous range,
	// and a hole is given gapGrace to close before it is treated as abandoned
	// (a rolled-back transaction consumes its seq permanently).
	gapSeq int64
	gapAt  time.Time
}

// gapGrace is how long a hole in the change log may persist before it is
// assumed to belong to a rolled-back transaction and skipped. Message inserts
// are short transactions, so a gap older than this is not an in-flight write.
const gapGrace = time.Minute

type messageSearchScope struct {
	chatID     int64
	topicID    int64
	sender     string
	start, end int64
	kind       string
}

func (scope messageSearchScope) filtered() bool {
	return scope.chatID > 0 || scope.sender != "" || scope.start > 0 || scope.end > 0 || scope.kind != ""
}

func (scope messageSearchScope) matches(hit messageSearchHit, chats map[int64]struct{}) bool {
	_, member := chats[hit.ChatID]
	date := hit.CreatedAt.Unix()
	return member && (scope.topicID == 0 || hit.TopicID == scope.topicID) &&
		(scope.sender == "" || strings.EqualFold(hit.From, scope.sender)) &&
		(scope.start == 0 || date >= scope.start) && (scope.end == 0 || date < scope.end) &&
		(scope.kind == "" || slices.Contains(hit.Kinds, scope.kind) ||
			scope.kind == "media" && (slices.Contains(hit.Kinds, "photo") || slices.Contains(hit.Kinds, "video")))
}

// Build from existing encrypted history on demand and consume only changed
// rows on later requests. Membership is always read from the same snapshot
// as the indexed message revisions.
func (h *Handlers) indexedMessageSearch(ctx context.Context, userID int64, query string, scope messageSearchScope) ([]messageSearchHit, error) {
	index := &h.messageIndex
	index.Lock()
	defer index.Unlock()

	tx, err := h.chat.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	// The watermark may only advance across a contiguous range of seq values.
	// message_search_changes takes seq from an IDENTITY at INSERT time, before
	// the transaction commits, so with more than one DB connection a later seq
	// can become visible before an earlier one. Jumping the watermark to
	// MAX(seq) would skip the still-in-flight row and that message would never
	// be indexed.
	var oldest, newest int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MIN(seq), 0), COALESCE(MAX(seq), 0) FROM message_search_changes`).
		Scan(&oldest, &newest); err != nil {
		return nil, err
	}
	if !index.ready || newest < index.revision || (oldest > 0 && oldest > index.revision+1) {
		// A full rebuild reads every message, so it does not depend on the log
		// at all: the watermark can move straight to newest.
		index.ready = false
		index.messages = make(map[int64]indexedMessage)
		index.postings = make(map[string]map[int64]struct{})
		if err := index.refresh(ctx, tx, h.cloud, `FROM messages m`); err != nil {
			return nil, err
		}
		index.ready = true
		index.revision = newest
		index.gapSeq = 0
	} else if newest > index.revision {
		safe, err := contiguousCeiling(ctx, tx, index.revision, newest)
		if err != nil {
			return nil, err
		}
		// Index everything reachable before the hole first: that progress is
		// free and does not depend on the hole ever closing.
		if safe > index.revision {
			if err := index.refresh(ctx, tx, h.cloud,
				`FROM (SELECT DISTINCT message_id FROM message_search_changes WHERE seq > $1 AND seq <= $2) delta
				LEFT JOIN messages m ON m.id = delta.message_id`, index.revision, safe); err != nil {
				return nil, err
			}
			index.revision = safe
		}
		if safe < newest {
			hole := safe + 1
			if index.gapSeq != hole {
				index.gapSeq, index.gapAt = hole, time.Now()
			} else if time.Since(index.gapAt) >= gapGrace {
				// The hole outlived the grace period. It may be a rolled-back
				// transaction (its seq is burned forever) or a very slow one,
				// and the two look identical from here. Skipping the seq would
				// lose a message if that writer eventually commits, so rebuild
				// from the messages themselves instead: a rebuild cannot miss
				// anything, and this path is rare by construction.
				index.ready = false
				index.messages = make(map[int64]indexedMessage)
				index.postings = make(map[string]map[int64]struct{})
				if err := index.refresh(ctx, tx, h.cloud, `FROM messages m`); err != nil {
					return nil, err
				}
				index.ready = true
				index.revision = newest
				index.gapSeq = 0
			}
		} else {
			index.gapSeq = 0
		}
	}

	rows, err := tx.QueryContext(ctx, `SELECT chat_id FROM chat_members WHERE user_id=$1 AND (CAST($2 AS BIGINT)=0 OR chat_id=$2)`, userID, scope.chatID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	chats := make(map[int64]struct{})
	for rows.Next() {
		var chatID int64
		if err := rows.Scan(&chatID); err != nil {
			return nil, err
		}
		chats[chatID] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return index.search(ctx, chats, query, scope)
}

// contiguousCeiling returns the highest seq reachable from `from` without
// crossing a hole in the change log. Rows above a hole are deliberately not
// returned: their predecessor may still be an in-flight transaction, and
// indexing past it would drop that message permanently.
func contiguousCeiling(ctx context.Context, tx *sql.Tx, from, _ int64) (int64, error) {
	// If the very next seq is absent, the watermark cannot move at all. This
	// also covers a log whose oldest row is far above `from` (pruned rows).
	var next int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MIN(seq), 0) FROM message_search_changes WHERE seq > $1`, from).
		Scan(&next); err != nil {
		return 0, err
	}
	if next != from+1 {
		return from, nil
	}
	// Walk to the first present seq whose successor is missing; that seq is the
	// last one reachable without crossing a hole.
	var end int64
	err := tx.QueryRowContext(ctx, `SELECT COALESCE(MIN(s.seq), 0) FROM message_search_changes s
		WHERE s.seq >= $1 AND NOT EXISTS (SELECT 1 FROM message_search_changes p WHERE p.seq = s.seq + 1)`, next).
		Scan(&end)
	if err != nil {
		return 0, err
	}
	if end == 0 {
		return from, nil
	}
	return end, nil
}

func (index *messageIndex) refresh(ctx context.Context, tx *sql.Tx, cipher *CloudCipher, source string, args ...any) error {
	id := "m.id"
	condition := "WHERE c.id IS NOT NULL AND m.deleted_at IS NULL AND v.message_id IS NULL"
	if len(args) > 0 {
		id = "delta.message_id"
		condition = ""
	}
	rows, err := tx.QueryContext(ctx, `SELECT `+id+`, COALESCE(c.id, 0), COALESCE(m.topic_id, 0),
		COALESCE(m.created_at, 0), CASE WHEN c.id IS NOT NULL AND m.deleted_at IS NULL AND v.message_id IS NULL THEN m.ciphertext END,
		COALESCE(m.nonce, ''), COALESCE(u.username, '')
		`+source+`
		LEFT JOIN users u ON u.id=m.sender_id
		LEFT JOIN chats c ON c.id = m.chat_id AND c.type IN `+cloudSearchTypes+`
		LEFT JOIN message_view_once v ON v.message_id = m.id `+condition, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var hit messageSearchHit
		var ciphertext sql.NullString
		var createdAt int64
		var nonce string
		if err := rows.Scan(&hit.ID, &hit.ChatID, &hit.TopicID, &createdAt, &ciphertext, &nonce, &hit.From); err != nil {
			return err
		}
		index.remove(hit.ID)
		if !ciphertext.Valid {
			continue
		}
		plaintext, err := cipher.Decrypt(ciphertext.String, nonce)
		if err != nil {
			continue
		}
		hit.Text = inlineSpoiler.ReplaceAllString(searchableMessageText(plaintext, 0), "▧")
		var attachmentNames []string
		if files, safe := envelopeMedia(plaintext); safe {
			for _, file := range files {
				if name := strings.TrimSpace(file.Name); name != "" {
					attachmentNames = append(attachmentNames, name)
				}
				if !slices.Contains(hit.Kinds, file.Kind) {
					hit.Kinds = append(hit.Kinds, file.Kind)
				}
			}
		}
		if strings.Contains(hit.Text, "https://") || strings.Contains(hit.Text, "http://") {
			hit.Kinds = append(hit.Kinds, "link")
		}
		names := strings.Join(attachmentNames, " · ")
		normalized := normalizeSearchText(hit.Text + " " + names)
		if normalized == "" && len(hit.Kinds) == 0 {
			continue
		}
		if hit.Text == "" {
			hit.Text = names
		}
		hit.CreatedAt = time.Unix(createdAt, 0).UTC()
		index.messages[hit.ID] = indexedMessage{hit: hit, normalized: normalized}
		for gram := range searchBigrams(normalized) {
			if index.postings[gram] == nil {
				index.postings[gram] = make(map[int64]struct{})
			}
			index.postings[gram][hit.ID] = struct{}{}
		}
	}
	return rows.Err()
}

func (index *messageIndex) remove(id int64) {
	message, ok := index.messages[id]
	if !ok {
		return
	}
	for gram := range searchBigrams(message.normalized) {
		ids := index.postings[gram]
		delete(ids, id)
		if len(ids) == 0 {
			delete(index.postings, gram)
		}
	}
	delete(index.messages, id)
}

func normalizeSearchText(text string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(strings.ToLower(text), "ё", "е")), " ")
}

func searchBigrams(text string) map[string]struct{} {
	grams := make(map[string]struct{})
	start, middle := -1, -1
	for end := range text {
		if start >= 0 {
			grams[text[start:end]] = struct{}{}
		}
		start, middle = middle, end
	}
	if start >= 0 {
		grams[text[start:]] = struct{}{}
	}
	return grams
}

func searchWords(text string) []string {
	return strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
}

func (index *messageIndex) candidateBigrams(term string) []string {
	runes := []rune(term)
	if len(runes) < 2 {
		return nil
	}
	if len(runes) < 4 {
		var rarest string
		for gram := range searchBigrams(term) {
			if rarest == "" || len(index.postings[gram]) < len(index.postings[rarest]) {
				rarest = gram
			}
		}
		return []string{rarest}
	}
	// A single edit leaves either the first or last two runes intact.
	// A transposition across the middle of a four-rune term can affect both.
	grams := []string{string(runes[:2]), string(runes[len(runes)-2:])}
	if len(runes) == 4 {
		grams = append(grams, string([]rune{runes[0], runes[2]}))
	}
	return grams
}

func (index *messageIndex) search(ctx context.Context, chats map[int64]struct{}, query string, scope messageSearchScope) ([]messageSearchHit, error) {
	terms := searchWords(query)
	if len(terms) == 0 {
		terms = []string{query}
	}
	// Exact matches can contain punctuation, including searches composed of
	// single-letter words. The rarest literal bigram suffices for that case.
	var exact string
	for gram := range searchBigrams(query) {
		if exact == "" || len(index.postings[gram]) < len(index.postings[exact]) {
			exact = gram
		}
	}
	bigrams := []string{exact}
	bestSize := -1
	var fuzzyGrams []string
	for _, term := range terms {
		grams := index.candidateBigrams(term)
		if len(grams) == 0 {
			continue
		}
		size := 0
		for _, gram := range grams {
			size += len(index.postings[gram])
		}
		if bestSize == -1 || size < bestSize {
			bestSize, fuzzyGrams = size, grams
		}
	}
	bigrams = append(bigrams, fuzzyGrams...)

	seen := make(map[int64]struct{})
	hits := make([]messageSearchHit, 0, 50)
	if exact == "" {
		for _, message := range index.messages {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if !scope.matches(message.hit, chats) {
				continue
			}
			if query == "" || strings.Contains(message.normalized, query) {
				hit := message.hit
				hit.Rank = 3
				hits = append(hits, hit)
			}
		}
	}
	for _, gram := range bigrams {
		for id := range index.postings[gram] {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if _, ok := seen[id]; ok {
				continue
			}
			seen[id] = struct{}{}
			message := index.messages[id]
			if !scope.matches(message.hit, chats) {
				continue
			}
			rank := rankMessage(message.normalized, query, terms)
			if rank > 0 {
				hit := message.hit
				hit.Rank = rank
				hits = append(hits, hit)
			}
		}
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Rank != hits[j].Rank {
			return hits[i].Rank > hits[j].Rank
		}
		return hits[i].ID > hits[j].ID
	})
	return hits[:min(len(hits), 50)], nil
}

func rankMessage(text, query string, terms []string) int {
	if strings.Contains(text, query) {
		return 3
	}
	rank := 2
	var words []string
	for _, term := range terms {
		if strings.Contains(text, term) {
			continue
		}
		needle := []rune(term)
		if len(needle) < 4 {
			return 0
		}
		if words == nil {
			words = searchWords(text)
		}
		found := false
		for _, word := range words {
			if oneSearchEdit(needle, []rune(word)) {
				found = true
				break
			}
		}
		if !found {
			return 0
		}
		rank = 1
	}
	return rank
}

func oneSearchEdit(a, b []rune) bool {
	if len(a) > len(b) {
		a, b = b, a
	}
	if len(b)-len(a) > 1 {
		return false
	}
	i := 0
	for i < len(a) && a[i] == b[i] {
		i++
	}
	if i == len(a) {
		return true
	}
	if len(a) < len(b) {
		return string(a[i:]) == string(b[i+1:])
	}
	if string(a[i+1:]) == string(b[i+1:]) {
		return true
	}
	return i+1 < len(a) && a[i] == b[i+1] && a[i+1] == b[i] && string(a[i+2:]) == string(b[i+2:])
}

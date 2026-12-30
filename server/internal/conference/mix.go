package conference

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Layout описывает, как источники раскладываются в кадре результата.
// Идентификаторы общие для плеера и диалога скачивания, чтобы выбранный при
// просмотре вид можно было переиспользовать при экспорте.
type Layout string

const (
	LayoutGrid    Layout = "grid"    // все источники плиткой
	LayoutSpeaker Layout = "speaker" // крупный слева, остальные столбцом справа
	LayoutScreen  Layout = "screen"  // экран целиком, камеры полосой снизу
	LayoutSolo    Layout = "solo"    // только один источник во весь кадр
)

const (
	mixWidth   = 1280
	mixHeight  = 720
	mixFPS     = 24
	mixTimeout = 30 * time.Minute
)

var (
	errMixUnavailable = errors.New("recording mix is unavailable")
	errMixNoTracks    = errors.New("recording has no playable tracks")
	// errInvalidLayout is a bad request, not a server fault: the caller sent a
	// layout name that does not exist. Keeping it apart from errMixUnavailable
	// (ffmpeg missing) lets the handler answer 400 instead of 500.
	errInvalidLayout = errors.New("unknown recording layout")
)

// MixRequest — то, что запрашивает плеер при экспорте.
type MixRequest struct {
	Layout Layout
	// Voices ограничивает набор голосов в миксе; пусто — все.
	Voices []string
	// Chat, если задан, вжигается в видео субтитрами в те моменты, когда
	// сообщения приходили в конференции. Текст приходит уже расшифрованным с
	// клиента (чат секретный бывает только у личных чатов, но конференция
	// хранится на сервере, поэтому клиент — единственное место, где он уже есть
	// в открытом виде, и второй путь расшифровки тут не нужен).
	Chat []MixChatMessage
}

// MixChatMessage is one chat line placed on the recording timeline.
type MixChatMessage struct {
	OffsetMS int64
	Name     string
	Text     string
}

// maxMixChatMessages bounds how much text is burned in. A very long chat would
// otherwise produce an unreadable wall of subtitles and a huge filter graph.
const maxMixChatMessages = 500

type source struct {
	path     string
	kind     string
	user     string
	startS   float64
	hasAudio bool
}

// Mix собирает (или отдаёт закэшированный) сведённый файл записи. Результат
// лежит рядом с дорожками, поэтому отдаётся тем же способом, что и трек.
func (s *Service) Mix(ctx context.Context, recordingID string, userID int64, req MixRequest) (string, error) {
	if req.Layout == "" {
		req.Layout = LayoutGrid
	}
	switch req.Layout {
	case LayoutGrid, LayoutSpeaker, LayoutScreen, LayoutSolo:
	default:
		return "", errInvalidLayout
	}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		return "", errMixUnavailable
	}
	sources, err := s.mixSources(recordingID, userID, req.Voices)
	if err != nil {
		return "", err
	}
	if len(sources) == 0 {
		return "", errMixNoTracks
	}

	key := mixKey(recordingID, req)
	out := filepath.Join(s.dir, "mix-"+key+".mp4")
	if info, err := os.Stat(out); err == nil && info.Size() > 0 {
		return out, nil
	}

	select {
	case s.mixSem <- struct{}{}:
		defer func() { <-s.mixSem }()
	case <-ctx.Done():
		return "", ctx.Err()
	}

	// Another request may have finished the same export while we queued.
	if info, err := os.Stat(out); err == nil && info.Size() > 0 {
		return out, nil
	}
	runCtx, cancel := context.WithTimeout(ctx, mixTimeout)
	defer cancel()
	temp := out + ".part"
	if err := s.runMix(runCtx, temp, sources, req); err != nil {
		_ = os.Remove(temp)
		return "", err
	}
	if err := os.Rename(temp, out); err != nil {
		_ = os.Remove(temp)
		return "", err
	}
	return out, nil
}

func mixKey(recordingID string, req MixRequest) string {
	voices := append([]string(nil), req.Voices...)
	for i := 1; i < len(voices); i++ {
		for j := i; j > 0 && voices[j] < voices[j-1]; j-- {
			voices[j], voices[j-1] = voices[j-1], voices[j]
		}
	}
	return recordingID + "-" + string(req.Layout) + "-" + strings.Join(voices, "_") + chatKeyPart(req.Chat)
}

// chatKeyPart makes the cache distinguish "with chat" from "without", and
// between different chat contents. A short hash is enough: the file is local.
func chatKeyPart(chat []MixChatMessage) string {
	if len(chat) == 0 {
		return ""
	}
	digest := sha256.Sum256([]byte(fmt.Sprint(chat)))
	return fmt.Sprintf("-chat%d-%x", len(chat), digest[:6])
}

func (s *Service) mixSources(recordingID string, userID int64, voices []string) ([]source, error) {
	if _, _, err := s.Recording(recordingID, userID); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT file_key,kind,username,offset_ms FROM conference_recording_tracks
		WHERE recording_id=$1 ORDER BY offset_ms,id`, recordingID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	allowed := map[string]bool{}
	for _, name := range voices {
		allowed[name] = true
	}
	var out []source
	for rows.Next() {
		var key, kind, user string
		var offset int64
		if err := rows.Scan(&key, &kind, &user, &offset); err != nil {
			return nil, err
		}
		if len(allowed) > 0 && !allowed[user] {
			continue
		}
		path := filepath.Join(s.dir, key)
		if info, err := os.Stat(path); err != nil || info.Size() == 0 {
			continue
		}
		item := source{path: path, kind: kind, user: user, startS: float64(offset) / 1000}
		item.hasAudio = probeAudio(path)
		out = append(out, item)
	}
	return out, rows.Err()
}

// probeAudio reports whether the file has an audio stream. ffmpeg aborts the
// whole graph if a referenced [n:a] stream does not exist, so this cannot be
// guessed from the kind alone (a broadcast track may be video-only).
func probeAudio(path string) bool {
	cmd := exec.Command("ffprobe", "-v", "error", "-select_streams", "a",
		"-show_entries", "stream=index", "-of", "csv=p=0", path)
	out, err := cmd.Output()
	return err == nil && strings.TrimSpace(string(out)) != ""
}

func (s *Service) runMix(ctx context.Context, out string, sources []source, req MixRequest) error {
	layout := req.Layout
	var video, audio []source
	for _, item := range sources {
		if item.kind == "audio" {
			audio = append(audio, item)
			continue
		}
		video = append(video, item)
		// A broadcast track carries both, so it feeds the audio mix too.
		if item.kind == "broadcast" && item.hasAudio {
			audio = append(audio, item)
		}
	}

	args := []string{"-y", "-hide_banner", "-loglevel", "error"}
	index := map[string]int{}
	for i, item := range sources {
		args = append(args, "-i", item.path)
		index[item.path+"|"+item.kind+"|"+item.user] = i
	}

	var graph []string
	// Solo shows a single source full-frame: prefer the shared screen or a
	// broadcast, exactly like the player without a pinned participant.
	if layout == LayoutSolo && len(video) > 1 {
		chosen := 0
		for i, item := range video {
			if item.kind == "screen" || item.kind == "broadcast" {
				chosen = i
				break
			}
		}
		video = []source{video[chosen]}
	}
	videoLabels := make([]string, len(video))
	for i, item := range video {
		tileW, tileH := tileSize(layout, i, len(video))
		graph = append(graph, fmt.Sprintf(
			"[%d:v]scale=%d:%d:force_original_aspect_ratio=decrease,setsar=1,pad=%d:%d:(ow-iw)/2:(oh-ih)/2:color=black,fps=%d,setpts=PTS-STARTPTS[v%d]",
			index[item.path+"|"+item.kind+"|"+item.user], tileW, tileH, tileW, tileH, mixFPS, i))
		videoLabels[i] = fmt.Sprintf("[v%d]", i)
	}

	videoMap := ""
	switch len(video) {
	case 0:
		graph = append(graph, fmt.Sprintf("color=c=black:s=%dx%d:r=%d:d=1[canvas]", mixWidth, mixHeight, mixFPS))
		videoMap = "[canvas]"
	case 1:
		graph = append(graph, fmt.Sprintf("%spad=%d:%d:(ow-iw)/2:(oh-ih)/2:color=black[vout]", videoLabels[0], mixWidth, mixHeight))
		videoMap = "[vout]"
	default:
		positions := make([]string, len(video))
		for i := range video {
			x, y := tilePosition(layout, i, len(video))
			positions[i] = fmt.Sprintf("%d_%d", x, y)
		}
		graph = append(graph, fmt.Sprintf("%sxstack=inputs=%d:layout=%s:fill=black[vout]",
			strings.Join(videoLabels, ""), len(video), strings.Join(positions, "|")))
		videoMap = "[vout]"
	}

	audioMap := ""
	if len(audio) > 0 {
		var labels []string
		for i, item := range audio {
			delay := int(item.startS * 1000)
			graph = append(graph, fmt.Sprintf("[%d:a]adelay=%d:all=1,aresample=async=1[a%d]",
				index[item.path+"|"+item.kind+"|"+item.user], delay, i))
			labels = append(labels, fmt.Sprintf("[a%d]", i))
		}
		graph = append(graph, fmt.Sprintf("%samix=inputs=%d:duration=longest:dropout_transition=0[aout]",
			strings.Join(labels, ""), len(audio)))
		audioMap = "[aout]"
	}

	// Chat is burned in as subtitles so each message appears exactly when it
	// arrived. It goes into the same filter graph as a final pass on the
	// composited frame: a separate -vf would conflict with -filter_complex.
	var srtPath string
	if len(req.Chat) > 0 {
		srtPath = out + ".srt"
		if err := os.WriteFile(srtPath, []byte(buildSRT(req.Chat)), 0600); err != nil {
			return err
		}
		defer os.Remove(srtPath)
		label := strings.TrimSuffix(strings.TrimPrefix(videoMap, "["), "]")
		graph = append(graph, fmt.Sprintf("[%s]subtitles=%s[vfinal]", label, escapeFilterPath(srtPath)))
		videoMap = "[vfinal]"
	}

	args = append(args, "-filter_complex", strings.Join(graph, ";"), "-map", videoMap)
	if audioMap != "" {
		args = append(args, "-map", audioMap, "-c:a", "aac", "-b:a", "128k")
	}
	args = append(args,
		"-c:v", "libx264", "-preset", "ultrafast", "-crf", "28",
		"-pix_fmt", "yuv420p", "-movflags", "+faststart",
		// The output goes to a ".part" file first, so the container format
		// cannot be inferred from the extension.
		"-f", "mp4", out)

	cmd := exec.CommandContext(ctx, "ffmpeg", args...)
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("ffmpeg: %w: %s", err, truncateOutput(output))
	}
	return nil
}

func truncateOutput(b []byte) string {
	const limit = 400
	if len(b) > limit {
		return string(b[:limit]) + "…"
	}
	return string(b)
}

// buildSRT renders the chat as SubRip subtitles on the recording timeline.
// Each message is shown for a few seconds from its own arrival time; messages
// that arrive together are kept apart so they don't overwrite each other.
func buildSRT(chat []MixChatMessage) string {
	const showFor = 4 * time.Second
	limit := len(chat)
	if limit > maxMixChatMessages {
		limit = maxMixChatMessages
	}
	var b strings.Builder
	block := 0
	for i := 0; i < limit; i++ {
		message := chat[i]
		if strings.TrimSpace(message.Text) == "" {
			continue
		}
		start := time.Duration(message.OffsetMS) * time.Millisecond
		if start < 0 {
			start = 0
		}
		end := start + showFor
		// Keep subtitle blocks from overlapping: the next message may arrive
		// sooner than showFor.
		if i+1 < limit {
			next := time.Duration(chat[i+1].OffsetMS) * time.Millisecond
			if next > start && next < end {
				end = next
			}
		}
		block++
		fmt.Fprintf(&b, "%d\n%s --> %s\n%s: %s\n\n",
			block, srtTime(start), srtTime(end), message.Name, srtText(message.Text))
	}
	return b.String()
}

func srtTime(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	total := d.Milliseconds()
	return fmt.Sprintf("%02d:%02d:%02d,%03d",
		total/3600000, total/60000%60, total/1000%60, total%1000)
}

// srtText keeps a message on one line and neutralises characters that would
// break the subtitle block structure.
func srtText(text string) string {
	text = strings.ReplaceAll(text, "\r", "")
	text = strings.ReplaceAll(text, "\n", " ")
	return strings.TrimSpace(text)
}

// escapeFilterPath escapes a path for use inside an ffmpeg filter argument.
// The subtitle path is generated by us (no user input), but the characters
// that ffmpeg treats specially still have to be escaped.
func escapeFilterPath(path string) string {
	replacer := strings.NewReplacer(
		`\\`, `\\\\`,
		`:`, `\:`,
		`'`, `\\'`,
		`,`, `\,`,
		`[`, `\[`,
		`]`, `\]`,
		`;`, `\;`,
	)
	return "'" + replacer.Replace(path) + "'"
}

// tileSize returns the on-canvas size for source i in the given layout.
func tileSize(layout Layout, i, count int) (int, int) {
	switch layout {
	case LayoutSpeaker:
		if i == 0 {
			return mixWidth * 3 / 4, mixHeight
		}
		return mixWidth / 4, mixHeight / maxInt(1, count-1)
	case LayoutScreen:
		if i == 0 {
			return mixWidth, mixHeight * 4 / 5
		}
		return mixWidth / maxInt(1, count-1), mixHeight / 5
	default:
		return mixWidth / gridColumns(count), mixHeight / gridRows(count)
	}
}

// tilePosition returns the top-left corner for source i in the given layout.
func tilePosition(layout Layout, i, count int) (int, int) {
	switch layout {
	case LayoutSpeaker:
		if i == 0 {
			return 0, 0
		}
		return mixWidth * 3 / 4, (i - 1) * (mixHeight / maxInt(1, count-1))
	case LayoutScreen:
		if i == 0 {
			return 0, 0
		}
		return (i - 1) * (mixWidth / maxInt(1, count-1)), mixHeight * 4 / 5
	default:
		columns := gridColumns(count)
		return (i % columns) * (mixWidth / columns), (i / columns) * (mixHeight / gridRows(count))
	}
}

func gridColumns(count int) int {
	columns := 1
	for columns*columns < count {
		columns++
	}
	return maxInt(1, columns)
}

func gridRows(count int) int {
	return maxInt(1, (count+gridColumns(count)-1)/gridColumns(count))
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// cleanupMixes удаляет закэшированные сборки удалённой записи.
func (s *Service) cleanupMixes(recordingID string) {
	matches, err := filepath.Glob(filepath.Join(s.dir, "mix-"+recordingID+"-*.mp4*"))
	if err != nil {
		return
	}
	for _, path := range matches {
		_ = os.Remove(path)
	}
}

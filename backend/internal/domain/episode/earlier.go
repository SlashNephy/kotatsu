package episode

import (
	"strings"
	"time"

	"github.com/SlashNephy/kotatsu/internal/domain"
)

// SeriesOf は、番組名から読んだシリーズ名 (作品名と編と期を揃えたもの) を返す。読めなければ空。
// シリーズ名は番組名だけから読むので、概要や記述子の話数は要らない。
func SeriesOf(name string) string {
	return Parse(&Source{Name: name, Description: "", Extended: "", SeriesEpisode: nil, Anime: nil}).Series
}

// TitleOf は、番組名から読んだ作品名を、ルールのキーワードに使える書き方で返す (#3276)。読めなければ空。
// Work や Series は比較するために空白を除いて長音符も変えるので、キーワードにすると元の番組名に一致しない。
func TitleOf(name string) string {
	stripped := decorationPattern.ReplaceAllString(normalizeName(name), " ")
	title := strings.TrimSpace(parseTitle(strings.TrimSpace(stripped)).work)

	// 番組名の途中のマークを空白にした作品名は、元の番組名にそのままは現れない。現れる所まで、後ろの語を落とす。
	normalized := domain.Normalize(name)
	for title != "" && !strings.Contains(normalized, title) {
		title = strings.TrimSpace(title[:max(strings.LastIndex(title, " "), 0)])
	}

	return title
}

// Aired は、前のエピソードを録らない (#1499) ときに比較する、始まりの時刻の付いたエピソード (放送、予約、録画)。
type Aired struct {
	Episode *Episode
	StartAt time.Time
}

// numbered は、シリーズ名と話数が読めたかどうかを返す。どちらかが読めないエピソードは、外しもせず、比較する相手にもしない。
func (a *Aired) numbered() bool {
	return a.Episode.Series != "" && a.Episode.Number > 0
}

// LaterEpisode は、target より前に始まり、シリーズ名が完全に一致し、話数が target より大きい相手のうち、一番大きい話数を返す。
// そうした相手が無いか、target のシリーズ名か話数が読めなければ 0 を返す (設計書 4.4、#1499)。
//
// シリーズ名は、局ごとの飾りの違いで別の期や編のエピソードを前のエピソードとみないよう、完全一致だけで比較する (SameSeries のように緩めない)。
// 開始で絞るのは、番組表に並ぶ翌週の 6 話で、今週の 5 話を外さないためである。
func LaterEpisode(target *Aired, opponents []*Aired) int {
	if !target.numbered() {
		return 0
	}
	later := 0
	for _, o := range opponents {
		if !o.numbered() || o.Episode.Series != target.Episode.Series || !o.StartAt.Before(target.StartAt) {
			continue
		}
		if o.Episode.Number > target.Episode.Number {
			later = max(later, o.Episode.Number)
		}
	}

	return later
}

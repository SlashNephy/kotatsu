package aribcaption

import (
	"math"
	"strings"
	"time"

	"github.com/SlashNephy/kotatsu/internal/lib/ts"
)

// Cue は、画面に出た ARIB 字幕 1 つ。Start と End は、録画を始めた日時からの時間。
type Cue struct {
	Start time.Duration
	End   time.Duration
	Text  string
}

// maxClockError は、放送の時刻から求めた字幕の時刻と、PTS の差を足した時刻が、これより離れたときに、PTS が変わったとみなす長さ。
// TOT は秒単位なので、2 つの時刻の差から求めた時間は 2 秒ほどずれうる。PTS が続く録画の時刻を変えないよう、TOT を比較に使う
// ほかの所 (設計書 3.7、6.1) と同じ長さにする。
const maxClockError = 10 * time.Second

// buildCues は、セグメント 1 つの字幕文 captions (ts.CaptionScanner が返したもの) をつなぎ、画面に出た字幕の区間にする (設計書 7.4)。
//
//   - 字幕の区間は、画面を消してから次に消すまでに書いた字幕文をつないだ 1 つの文にする。字幕の履歴が、画面を消すまでの字幕文を
//     つないで出すのと同じ文になる。始まりは最初の字幕文、終わりは次に画面を消した字幕文の時刻にする。
//   - 最後まで画面を消さなかった字幕は、セグメントの最後の映像 (lastVideoPTS) まで出ていたものとする。最後の映像が分からなければ、
//     最後の字幕文の時刻までにする。
//   - 文の前後の空白と改行は除き、空になった字幕は残さない。始まりは、空白でない文を書いた最初の字幕文の時刻にする。
//
// 時刻は、CM の区間と同じく、セグメントの最初の I フレームの PTS (base) を 0 にした再生の時間に、offset (録画を始めた日時からの
// セグメントの始まり) を足したものにする (#1811)。PTS は一周するので、字幕文ごとに前の字幕文との差を足していく。
// 途切れた録画を 1 本につないだファイルでは、途切れた間に PTS が別の値に変わることがある。elapsed (ts.Timeline.Elapsed) が放送の時刻から
// 求めた時間が、PTS の差を足した時間と maxClockError より離れていれば、放送の時刻から求めた時間を使う (設計書 6.1)。
// 録画を始めた日時より前に出た字幕は始まりを 0 にそろえ、それまでに終わった字幕は破棄する (字幕の自動生成と同じ)。
func buildCues(
	captions []ts.Caption, base int64, lastVideoPTS *int64, offset time.Duration, elapsed func(packet, pts int64) (time.Duration, bool),
) []Cue {
	cues := []Cue{}
	if len(captions) == 0 {
		return cues
	}
	toDuration := func(ticks int64) time.Duration { return time.Duration(ticks) * time.Second / ts.PTSClock }
	// sum は、base から、字幕文ごとの PTS の差を足した時間。放送の時刻から求めた時間は足さないので、元の PTS に戻れば、正しい時間に戻る。
	// found は、最後に求めた時刻の、放送の時刻から求めた時間。known は、それが分かったかどうか。
	var sum, at, found time.Duration
	var known bool
	prev := base
	locate := func(packet, pts int64) time.Duration {
		sum += toDuration(ts.PTSDiff(prev, pts))
		prev = pts
		found, known = elapsed(packet, pts)
		if known && (found-sum).Abs() > maxClockError {
			return found
		}

		return sum
	}
	var screen strings.Builder
	// startSum は、start を求めたときの sum。
	var start, startSum time.Duration
	emit := func(end time.Duration) {
		switch {
		case !known:
			// 始まりに放送の時刻を使わなかったときと同じ終わりにする。
			end = max(end, startSum)
		case start != startSum && end < max(start, startSum):
			// 始まりには放送の時刻を使い、PTS の差を足した終わりは始まりと前後するので、終わりにも放送の時刻を使う。
			end = found
		}
		text := strings.TrimSpace(screen.String())
		screen.Reset()
		e := offset + end
		if text == "" || e <= 0 {
			return
		}
		// 画面を消す字幕文の PTS が、前の字幕文より戻っていても、終わりは始まりより前にしない。
		s := max(offset+start, 0)
		cues = append(cues, Cue{Start: s, End: max(e, s), Text: text})
	}
	for _, c := range captions {
		at = locate(c.Packet, c.PTS)
		if c.Cleared {
			emit(at)
		}
		if c.Text == "" {
			continue
		}
		// 空白だけの字幕文の後に書いた文は、空白の時刻からではなく、文を書いた時刻から始める。
		if strings.TrimSpace(screen.String()) == "" {
			start, startSum = at, sum
		}
		screen.WriteString(c.Text)
	}
	end := at
	if lastVideoPTS != nil {
		end = max(end, locate(math.MaxInt64, *lastVideoPTS))
	}
	emit(end)

	return cues
}

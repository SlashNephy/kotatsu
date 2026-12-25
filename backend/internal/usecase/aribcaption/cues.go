package aribcaption

import (
	"slices"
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

// maxGapSkew は、途切れた区間の始まりと、映像の PTS が戻った所の時刻のずれとして見込む上限。
// セグメントを書いた mikan どうしの時計のずれとして見込む上限 (設計書 5.4) と同じにする。
const maxGapSkew = time.Minute

// gap は、録画の途切れた区間 (recordings.gaps の要素)。
type gap struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}

// timeline は、セグメント 1 つの PTS を、録画を始めた日時からの時間に直すのに要るもの。
type timeline struct {
	// recordedFrom は録画を始めた日時、startedAt はセグメントを書き始めた日時。
	recordedFrom time.Time
	startedAt    time.Time
	// base は、セグメントの最初の I フレームの PTS。lastVideoPTS は最後の映像の PTS で、分からなければ nil。
	base         int64
	lastVideoPTS *int64
	// rewinds は、セグメントの途中で映像の PTS が戻った所。
	rewinds []ts.VideoRewind
	// gaps は、セグメントの途中の途切れた区間。
	gaps []gap
}

// nearestGap は、gaps のうち、時刻 at に最も近い時刻に始まる区間の番号を返す。maxGapSkew より離れた区間しかなければ -1 を返す。
func nearestGap(gaps []gap, at time.Time) int {
	index, nearest := -1, maxGapSkew
	for i, g := range gaps {
		if distance := g.From.Sub(at).Abs(); distance <= nearest {
			index, nearest = i, distance
		}
	}

	return index
}

// rewound は、字幕文 c が、映像の PTS が戻った所 r より後のものかどうかを返す。
// 戻る前の最後の映像と、戻った後の最初の映像の間に届いた字幕文は、PTS が近いほうのものとする。
func rewound(c *ts.Caption, r *ts.VideoRewind) bool {
	if c.Packet > r.Packet {
		return true
	}
	if c.Packet < r.BeforePacket {
		return false
	}
	before, after := ts.PTSDiff(r.Before, c.PTS), ts.PTSDiff(r.After, c.PTS)

	return max(after, -after) < max(before, -before)
}

// buildCues は、セグメント 1 つの字幕文 captions (ts.CaptionScanner が返したもの) をつなぎ、画面に出た字幕の区間にする (設計書 7.4)。
//
//   - 字幕の区間は、画面を消してから次に消すまでに書いた字幕文をつないだ 1 つの文にする。字幕の履歴が、画面を消すまでの字幕文を
//     つないで出すのと同じ文になる。始まりは最初の字幕文、終わりは次に画面を消した字幕文の時刻にする。
//   - 最後まで画面を消さなかった字幕は、セグメントの最後の映像 (lastVideoPTS) まで出ていたものとする。最後の映像が分からなければ、
//     最後の字幕文の時刻までにする。
//   - 文の前後の空白と改行は除き、空になった字幕は残さない。始まりは、空白でない文を書いた最初の字幕文の時刻にする。
//
// 時刻は、CM の区間と同じく、セグメントの最初の I フレームの PTS (base) を 0 にした再生の時間に、録画を始めた日時からの
// セグメントの始まりを足したものにする (#1811)。PTS は一周するので、字幕文ごとに前の字幕文との差を足していく。
// 映像の PTS が戻った所は途切れたとみなし、戻った後の映像を前の映像の続きにして、そこにある途切れた区間の長さを足す (設計書 6.1)。
// 画面は、この時刻からそれまでの途切れた区間の長さを引いて再生位置にするので、足さないと、その長さだけ手前へ移ってしまう。
// 録画を始めた日時より前に出た字幕は始まりを 0 にそろえ、それまでに終わった字幕は破棄する (字幕の自動生成と同じ)。
func buildCues(captions []ts.Caption, tl *timeline) []Cue {
	cues := []Cue{}
	if len(captions) == 0 {
		return cues
	}
	toDuration := func(ticks int64) time.Duration { return time.Duration(ticks) * time.Second / ts.PTSClock }
	offset := tl.startedAt.Sub(tl.recordedFrom)
	var at time.Duration
	prev, rewinds := tl.base, tl.rewinds
	// gaps は、まだ長さを足していない途切れた区間。1 つの区間の長さを 2 回足さないよう、足したら除く。
	gaps := slices.Clone(tl.gaps)
	advance := func(pts int64) {
		at += toDuration(ts.PTSDiff(prev, pts))
		prev = pts
	}
	rewind := func() {
		advance(rewinds[0].Before)
		if i := nearestGap(gaps, tl.startedAt.Add(at)); i >= 0 {
			at += gaps[i].To.Sub(gaps[i].From)
			gaps = slices.Delete(gaps, i, i+1)
		}
		prev, rewinds = rewinds[0].After, rewinds[1:]
	}
	var screen strings.Builder
	var start time.Duration
	emit := func(end time.Duration) {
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
		for len(rewinds) > 0 && rewound(&c, &rewinds[0]) {
			rewind()
		}
		advance(c.PTS)
		if c.Cleared {
			emit(at)
		}
		if c.Text == "" {
			continue
		}
		// 空白だけの字幕文の後に書いた文は、空白の時刻からではなく、文を書いた時刻から始める。
		if strings.TrimSpace(screen.String()) == "" {
			start = at
		}
		screen.WriteString(c.Text)
	}
	end := at
	if tl.lastVideoPTS != nil {
		for len(rewinds) > 0 {
			rewind()
		}
		advance(*tl.lastVideoPTS)
		end = max(end, at)
	}
	emit(end)

	return cues
}

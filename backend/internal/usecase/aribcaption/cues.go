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

// maxGapSkew は、記録した途切れた区間やセグメントの終わりと、映像の PTS から求めた時刻のずれとして見込む上限。
// セグメントを書いた mikan どうしの時計のずれとして見込む上限 (設計書 5.4) と同じにする。
const maxGapSkew = time.Minute

// gap は、録画の途切れた区間 (recordings.gaps の要素)。
type gap struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}

// timeline は、セグメント 1 つの PTS を、録画を始めた日時からの時間に直すのに要るもの。
type timeline struct {
	// recordedFrom は録画を始めた日時、startedAt と endedAt はセグメントを書き始めた日時と書き終えた日時。
	recordedFrom time.Time
	startedAt    time.Time
	endedAt      time.Time
	// base は、セグメントの最初の I フレームの PTS。lastVideoPTS は最後の映像の PTS で、分からなければ nil。
	base         int64
	lastVideoPTS *int64
	// jumps は、セグメントの途中で映像の PTS が飛んだ所。
	jumps []ts.VideoJump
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

// passed は、字幕文 c が、映像の PTS が飛んだ所 j より後のものかどうかを返す。
// 飛ぶ前の最後の映像と、飛んだ後の最初の映像の間に届いた字幕文は、PTS が近いほうのものとする。
func passed(c *ts.Caption, j *ts.VideoJump) bool {
	if c.Packet > j.Packet {
		return true
	}
	if c.Packet < j.BeforePacket {
		return false
	}
	before, after := ts.PTSDiff(j.Before, c.PTS), ts.PTSDiff(j.After, c.PTS)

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
// 途切れた間に放送局の PTS が別の値に変わった所では、飛んだ後の映像を前の映像の続きにして、そこにある途切れた区間の長さを足す (設計書 6.1)。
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
	prev, jumps := tl.base, tl.jumps
	// gaps は、まだ長さを足していない途切れた区間。1 つの区間の長さを 2 回足さないよう、通り過ぎたら除く。
	// renumbered は、PTS が別の値に変わった所を、もう通ったかどうか。
	gaps, renumbered := slices.Clone(tl.gaps), false
	advance := func(pts int64) {
		at += toDuration(ts.PTSDiff(prev, pts))
		prev = pts
	}
	jump := func() {
		j := jumps[0]
		jumps = jumps[1:]
		// joint は飛ぶ前の最後の映像の時刻、landed は、PTS が続いているとしたときの、飛んだ後の最初の映像の日時。
		joint := at + toDuration(ts.PTSDiff(prev, j.Before))
		skipped := toDuration(ts.PTSDiff(j.Before, j.After))
		landed := tl.startedAt.Add(joint + skipped)
		// expected は、landed が、まだ通っていない途切れた区間の終わりに合うかどうか。
		expected := slices.ContainsFunc(gaps, func(g gap) bool { return g.To.Sub(landed).Abs() <= maxGapSkew })
		var missing time.Duration
		i := nearestGap(gaps, tl.startedAt.Add(joint))
		if i >= 0 {
			missing = gaps[i].To.Sub(gaps[i].From)
			gaps = slices.Delete(gaps, i, i+1)
		}
		// continued は、PTS が続いているとみなすかどうか。映像が欠けただけでも、PTS は続いたまま先へ飛ぶ。
		var continued bool
		switch {
		case skipped < 0:
			// 前に先へ飛んで変わったのを見分けられず、時刻が進みすぎていても、元の PTS の続きに戻れば正しい時刻に戻る。
			continued = i < 0 && expected
		case i < 0:
			// 途切れた区間の記録がなければ、書き終えた日時も確かではない (インポートした録画の番組の終わりなど) ので、見分けない。
			continued = true
		case landed.After(tl.endedAt.Add(maxGapSkew)):
			continued = false
		default:
			// PTS が一度変わった後は、元の PTS の続きに戻ることがあるので、途切れた区間の終わりに合うときだけ、続いているとみなす。
			continued = expected || !renumbered
		}
		if continued {
			return
		}
		at, prev, renumbered = joint+missing, j.After, true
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
		for len(jumps) > 0 && passed(&c, &jumps[0]) {
			jump()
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
		for len(jumps) > 0 {
			jump()
		}
		advance(*tl.lastVideoPTS)
		end = max(end, at)
	}
	emit(end)

	return cues
}

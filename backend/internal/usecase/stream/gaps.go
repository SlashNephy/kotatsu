package stream

import (
	"context"
	"errors"
	"slices"
	"time"
	"uuid"

	"github.com/SlashNephy/kotatsu/internal/lib/ts"
)

const (
	// gapLag は、録画の記録の途切れが、映像の途切れより遅れて始まる長さの上限。データが 10 秒届かないとストリームが切れたとみなすので
	// (設計書 5.4)、記録の途切れは、映像がなくなってから最大 10 秒遅れて始まる。手前の I フレームまでの分も含める。
	gapLag = 10*time.Second + ts.MaxKeyframeInterval
	// gapLead は、録画の記録の途切れが、映像の途切れより早く始まる長さの上限。
	gapLead = ts.MaxKeyframeInterval
	// shortJump は、再生の時間に残った I フレームの間隔を、途切れとみなす下限。続く I フレームの間隔より長くする。
	shortJump = time.Second
)

// Gap は、録画の途切れた区間 (recordings.gaps の要素)。
type Gap struct {
	From time.Time
	To   time.Time
}

// jump は、続く I フレームの間の、途切れとみなせる所。
type jump struct {
	// at と next は、手前と後の I フレームの、再生の時間。
	at, next time.Duration
	// removed は、間の時間を再生の時間から除いたかどうか。除いていなければ、PTS の差 length だけ再生の時間を進めている。
	removed bool
	length  time.Duration
}

// jumps は、I フレームの並び points から、途切れとみなせる所を、順に返す。
func jumps(points []Keyframe) []jump {
	found := []jump{}
	for i := 1; i < len(points); i++ {
		prev, next := points[i-1], points[i]
		j := jump{at: prev.At, next: next.At, removed: true, length: 0}
		if prev.PTS < 0 {
			// インデックスのないセグメントは、始まりの位置しか分からないので、途切れは、その終わりにあるとみなす。
			j.at = next.At
		}
		if prev.PTS >= 0 && next.PTS >= 0 {
			// walk は、つながっているとみなした I フレームの間だけ、PTS の差だけ時間を進める。
			j.length = time.Duration(ts.PTSDiff(prev.PTS, next.PTS)) * time.Second / ts.PTSClock
			j.removed = next.At-prev.At != j.length
		}
		if j.removed || j.length > shortJump {
			found = append(found, j)
		}
	}

	return found
}

// mayKeep は、途切れた区間 gap が、再生の時間に残りうるほど短いかどうかを返す。walk は、ts.MaxKeyframeInterval を超える間を、いつも除く。
func mayKeep(gap *Gap, recordedFrom time.Time) bool {
	length := gap.To.Sub(gap.From)

	return gap.To.After(recordedFrom) && length > 0 && length <= ts.MaxKeyframeInterval
}

// keptGaps は、途切れた区間 gaps (始まりの順) のそれぞれについて、再生の時間に残っている長さを返す。
//
// 配信は、I フレームの間隔が ts.MaxKeyframeInterval 以下の途切れを、再生の時間に残す (walk)。そのため、短い途切れは、残っていれば区間の長さ、
// 除いていれば 0 になり、それより長い途切れは、いつも 0 になる。記録の途切れと映像の途切れは位置がずれるので、
// 記録の途切れから求めた再生の時間に最も近い所と対応付ける。どちらも始まりの順に並ぶので、対応付けた所より前は、後の途切れに使わない。
// 映像に途切れがなければ、何も除いていないので、残っているとみなす。
func keptGaps(points []Keyframe, recordedFrom time.Time, gaps []Gap) []time.Duration {
	kept := make([]time.Duration, len(gaps))
	found := jumps(points)
	// 日時 wall は、再生の時間の position に当たる。途切れを対応付けるたびに進め、前の途切れのずれを、後の途切れに持ち越さない。
	wall, position := recordedFrom, time.Duration(0)
	unused := 0
	for i := range gaps {
		gap := &gaps[i]
		if !gap.To.After(recordedFrom) {
			continue
		}
		at := position + max(gap.From.Sub(wall), 0)
		length := gap.To.Sub(gap.From)
		short := mayKeep(gap, recordedFrom)
		nearest, distance := -1, time.Duration(0)
		for k := unused; k < len(found); k++ {
			j := &found[k]
			if j.at < at-gapLag || j.at > at+gapLead {
				continue
			}
			// 残した途切れは、ストリームが切れたとみなすのを待たないので、記録の位置の近くだけを探す。除いた所があれば、その後の
			// I フレームの間隔が空いた所 (受信が戻った直後など) より優先する。
			if !j.removed && (!short || j.length < length/2 || j.at < at-gapLead || (nearest >= 0 && found[nearest].removed)) {
				continue
			}
			if d := (j.at - at).Abs(); nearest < 0 || d < distance {
				nearest, distance = k, d
			}
		}
		if nearest >= 0 {
			unused = nearest + 1
		}
		if short && (nearest < 0 || !found[nearest].removed) {
			// 録り始めるより前の分は、再生の時間に含まれない。
			kept[i] = min(length, gap.To.Sub(recordedFrom))

			continue
		}
		wall, position = gap.To, at
		if nearest >= 0 {
			position = found[nearest].next
		}
	}

	return kept
}

// KeptGaps は、録画の途切れた区間 gaps のそれぞれについて、配信が再生の時間に残している長さを、gaps と同じ順に返す (#3286)。
// 録画の位置を求める側 (画面とチャプター) が、配信が再生の時間から除いた分だけを差し引くのに使う (設計書 7.2)。
// 残りうるほど短い途切れがなければ、セグメントのインデックスを読まない。流せるセグメントがないか、このインスタンスにマウントしていなければ、
// 短い途切れは残っているとみなす。
func (s *RecordingSource) KeptGaps(ctx context.Context, recordingID uuid.UUID, recordedFrom time.Time, gaps []Gap) ([]time.Duration, error) {
	if !slices.ContainsFunc(gaps, func(gap Gap) bool { return mayKeep(&gap, recordedFrom) }) {
		return make([]time.Duration, len(gaps)), nil
	}
	points := []Keyframe{}
	recording, err := s.Open(ctx, recordingID)
	switch {
	case err == nil:
		points = recording.KeyframePoints()
	case errors.Is(err, ErrNotMounted), errors.Is(err, ErrNoSegment):
	default:
		return nil, err
	}

	return keptGaps(points, recordedFrom, gaps), nil
}

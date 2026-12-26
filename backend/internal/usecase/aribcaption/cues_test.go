package aribcaption_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/SlashNephy/kotatsu/internal/lib/ts"
	"github.com/SlashNephy/kotatsu/internal/usecase/aribcaption"
)

// sec は、PTS の 1 秒 (90 kHz)。
const sec = ts.PTSClock

// ptsMax は、PTS (33 ビット) が一周する値。
const ptsMax = 1 << 33

// lastLine は、最後まで画面を消さなかった字幕の文。
const lastLine = "おしまい"

// TestBuildCues は、画面を消すまでの字幕文をつないで字幕の区間にし、最初の I フレームを 0 にした時間に、セグメントの始まりを足すことを確認する。
func TestBuildCues(t *testing.T) {
	t.Parallel()

	recordedFrom := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name      string
		captions  []ts.Caption
		base      int64
		lastVideo *int64
		offset    time.Duration
		want      []aribcaption.Cue
	}{
		{
			name: "画面を消すまでの字幕文をつなぎ、次に消した時刻で終える",
			captions: []ts.Caption{
				{PTS: 10 * sec, Text: "", Cleared: true},
				{PTS: 12 * sec, Text: "こんにちは", Cleared: true},
				{PTS: 13 * sec, Text: "\nさようなら", Cleared: false},
				{PTS: 15 * sec, Text: "またね", Cleared: true},
				{PTS: 17 * sec, Text: "", Cleared: true},
			},
			base: 10 * sec, offset: time.Minute,
			want: []aribcaption.Cue{
				{Start: time.Minute + 2*time.Second, End: time.Minute + 5*time.Second, Text: "こんにちは\nさようなら"},
				{Start: time.Minute + 5*time.Second, End: time.Minute + 7*time.Second, Text: "またね"},
			},
		},
		{
			name: "最後まで消さなかった字幕は、最後の映像まで出す",
			captions: []ts.Caption{
				{PTS: 12 * sec, Text: lastLine, Cleared: true},
			},
			base: 10 * sec, lastVideo: new(int64(40 * sec)),
			want: []aribcaption.Cue{{Start: 2 * time.Second, End: 30 * time.Second, Text: lastLine}},
		},
		{
			name: "最後の映像が分からなければ、最後の字幕文の時刻までにする",
			captions: []ts.Caption{
				{PTS: 12 * sec, Text: lastLine, Cleared: true},
			},
			base: 10 * sec,
			want: []aribcaption.Cue{{Start: 2 * time.Second, End: 2 * time.Second, Text: lastLine}},
		},
		{
			name: "前後の空白と改行は除き、空になった字幕は残さない",
			captions: []ts.Caption{
				{PTS: 11 * sec, Text: "　", Cleared: true},
				{PTS: 12 * sec, Text: "\n台詞 ", Cleared: true},
				{PTS: 14 * sec, Text: "", Cleared: true},
			},
			base: 10 * sec,
			want: []aribcaption.Cue{{Start: 2 * time.Second, End: 4 * time.Second, Text: "台詞"}},
		},
		{
			name: "録画を始める前に出た字幕は 0 から、それまでに終わった字幕は破棄する",
			captions: []ts.Caption{
				{PTS: 2 * sec, Text: "前", Cleared: true},
				{PTS: 5 * sec, Text: "またぐ", Cleared: true},
				{PTS: 20 * sec, Text: "", Cleared: true},
			},
			base: 10 * sec,
			want: []aribcaption.Cue{{Start: 0, End: 10 * time.Second, Text: "またぐ"}},
		},
		{
			name: "PTS が一周しても、前の字幕文からの差で時刻を進める",
			captions: []ts.Caption{
				{PTS: ptsMax - 2*sec, Text: "一周の前", Cleared: true},
				{PTS: 3 * sec, Text: "一周の後", Cleared: true},
				{PTS: 6 * sec, Text: "", Cleared: true},
			},
			base: ptsMax - 4*sec,
			want: []aribcaption.Cue{
				{Start: 2 * time.Second, End: 7 * time.Second, Text: "一周の前"},
				{Start: 7 * time.Second, End: 10 * time.Second, Text: "一周の後"},
			},
		},
		{
			name: "画面を消す字幕文の PTS が戻っても、終わりは始まりより前にしない",
			captions: []ts.Caption{
				{PTS: 20 * sec, Text: "未来", Cleared: true},
				{PTS: 18 * sec, Text: "", Cleared: true},
			},
			base: 10 * sec,
			want: []aribcaption.Cue{{Start: 10 * time.Second, End: 10 * time.Second, Text: "未来"}},
		},
		{
			name: "空白だけの字幕文の後に書いた文は、文を書いた時刻から始める",
			captions: []ts.Caption{
				{PTS: 11 * sec, Text: "　", Cleared: true},
				{PTS: 13 * sec, Text: "台詞", Cleared: false},
				{PTS: 15 * sec, Text: "", Cleared: true},
			},
			base: 10 * sec,
			want: []aribcaption.Cue{{Start: 3 * time.Second, End: 5 * time.Second, Text: "台詞"}},
		},
		{
			name: "字幕文がなければ、区間もない",
			base: 10 * sec,
			want: []aribcaption.Cue{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, aribcaption.BuildCues(tt.captions, tt.base, tt.lastVideo, recordedFrom, tt.offset, 0, nil, nil))
		})
	}
}

// TestBuildCuesAcrossJumps は、映像の PTS が飛んだ所で、途切れた間に PTS が変わったのか、PTS が続いているのかを見分け、
// 変わったときだけ、前の映像の続きに途切れた区間の長さを足した時刻にすることを確認する。
func TestBuildCuesAcrossJumps(t *testing.T) {
	t.Parallel()

	// before と after は、映像の PTS が飛ぶ前と後の字幕の文。
	const before, after = "つなぎ目の前", "つなぎ目の後"
	recordedFrom := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	// gapAt は、録画を始めてから from 後に、length だけ途切れた区間を返す。
	gapAt := func(from, length time.Duration) aribcaption.Gap {
		return aribcaption.Gap{From: recordedFrom.Add(from), To: recordedFrom.Add(from + length)}
	}
	tests := []struct {
		name      string
		captions  []ts.Caption
		base      int64
		lastVideo *int64
		offset    time.Duration
		// ended は、録画を始めてからセグメントを書き終えるまでの長さ。PTS が先へ飛ぶときだけ使う。
		ended time.Duration
		jumps []ts.VideoJump
		gaps  []aribcaption.Gap
		want  []aribcaption.Cue
	}{
		{
			// 途切れた間に PTS が 5 分戻った。つなぎ目から字幕までの長さは、字幕の間の PTS の差ではなく、映像の PTS で分かる。
			name: "映像の PTS が戻った所で、途切れた区間の長さを足す",
			captions: []ts.Caption{
				{PTS: 1590 * sec, Packet: 10, Text: before, Cleared: true},
				{PTS: 1595 * sec, Packet: 20, Text: "", Cleared: true},
				{PTS: 1420 * sec, Packet: 40, Text: after, Cleared: true},
				{PTS: 1425 * sec, Packet: 50, Text: "", Cleared: true},
			},
			base: 1000 * sec, offset: time.Minute,
			jumps: []ts.VideoJump{{BeforePacket: 29, Packet: 30, Before: 1600 * sec, After: 1300 * sec}},
			gaps:  []aribcaption.Gap{gapAt(11*time.Minute+2*time.Second, 30*time.Second)},
			want: []aribcaption.Cue{
				{Start: 10*time.Minute + 50*time.Second, End: 10*time.Minute + 55*time.Second, Text: before},
				{Start: 13*time.Minute + 30*time.Second, End: 13*time.Minute + 35*time.Second, Text: after},
			},
		},
		{
			name: "映像の PTS が何度戻っても、それぞれに最も近い途切れた区間の長さを足す",
			captions: []ts.Caption{
				{PTS: 100 * sec, Packet: 10, Text: before, Cleared: true},
				{PTS: 101 * sec, Packet: 11, Text: "", Cleared: true},
				{PTS: 12 * sec, Packet: 50, Text: after, Cleared: true},
				{PTS: 13 * sec, Packet: 51, Text: "", Cleared: true},
			},
			base: 90 * sec,
			jumps: []ts.VideoJump{
				{BeforePacket: 19, Packet: 20, Before: 110 * sec, After: 50 * sec},
				{BeforePacket: 39, Packet: 40, Before: 55 * sec, After: 10 * sec},
			},
			gaps: []aribcaption.Gap{gapAt(21*time.Second, 8*time.Second), gapAt(34*time.Second, 40*time.Second)},
			want: []aribcaption.Cue{
				{Start: 10 * time.Second, End: 11 * time.Second, Text: before},
				{Start: 75 * time.Second, End: 76 * time.Second, Text: after},
			},
		},
		{
			// つなぎ目よりずっと前の字幕の PTS が、戻った後の PTS のほうに近い。
			name: "戻る前の映像の間に届いた字幕は、PTS にかかわらず戻る前のものとする",
			captions: []ts.Caption{
				{PTS: 1310 * sec, Packet: 10, Text: before, Cleared: true},
				{PTS: 1315 * sec, Packet: 20, Text: "", Cleared: true},
			},
			base:  1000 * sec,
			jumps: []ts.VideoJump{{BeforePacket: 29, Packet: 30, Before: 1600 * sec, After: 1300 * sec}},
			gaps:  []aribcaption.Gap{gapAt(10*time.Minute, 30*time.Second)},
			want:  []aribcaption.Cue{{Start: 310 * time.Second, End: 315 * time.Second, Text: before}},
		},
		{
			// セグメントを書いた時計がずれていて、映像の時刻では、途切れた区間が終わった後に戻ったように見える。
			name: "途切れた区間が短くても、1 分以内に始まれば長さを足す",
			captions: []ts.Caption{
				{PTS: 2 * sec, Packet: 30, Text: after, Cleared: true},
				{PTS: 3 * sec, Packet: 31, Text: "", Cleared: true},
			},
			base:  1000 * sec,
			jumps: []ts.VideoJump{{BeforePacket: 19, Packet: 20, Before: 1106 * sec, After: 1 * sec}},
			gaps:  []aribcaption.Gap{gapAt(100*time.Second, 5*time.Second)},
			want:  []aribcaption.Cue{{Start: 112 * time.Second, End: 113 * time.Second, Text: after}},
		},
		{
			name: "映像の PTS が続けて戻っても、同じ途切れた区間の長さは 1 回だけ足す",
			captions: []ts.Caption{
				{PTS: 12 * sec, Packet: 50, Text: after, Cleared: true},
				{PTS: 13 * sec, Packet: 51, Text: "", Cleared: true},
			},
			base: 90 * sec,
			jumps: []ts.VideoJump{
				{BeforePacket: 19, Packet: 20, Before: 110 * sec, After: 50 * sec},
				{BeforePacket: 39, Packet: 40, Before: 55 * sec, After: 10 * sec},
			},
			gaps: []aribcaption.Gap{gapAt(50*time.Second, 20*time.Second)},
			want: []aribcaption.Cue{{Start: 47 * time.Second, End: 48 * time.Second, Text: after}},
		},
		{
			name: "離れた途切れた区間しかなければ、前の映像の続きとする",
			captions: []ts.Caption{
				{PTS: 1002 * sec, Packet: 10, Text: before, Cleared: true},
				{PTS: 1003 * sec, Packet: 11, Text: "", Cleared: true},
				{PTS: 2 * sec, Packet: 30, Text: after, Cleared: true},
				{PTS: 3 * sec, Packet: 31, Text: "", Cleared: true},
			},
			base:  1000 * sec,
			jumps: []ts.VideoJump{{BeforePacket: 19, Packet: 20, Before: 1010 * sec, After: 1 * sec}},
			gaps:  []aribcaption.Gap{gapAt(5*time.Minute, time.Minute)},
			want: []aribcaption.Cue{
				{Start: 2 * time.Second, End: 3 * time.Second, Text: before},
				{Start: 11 * time.Second, End: 12 * time.Second, Text: after},
			},
		},
		{
			name: "最後まで消さなかった字幕は、映像の PTS が戻っても、最後の映像まで出す",
			captions: []ts.Caption{
				{PTS: 1002 * sec, Packet: 10, Text: lastLine, Cleared: true},
			},
			base: 1000 * sec, lastVideo: new(int64(21 * sec)),
			jumps: []ts.VideoJump{{BeforePacket: 19, Packet: 20, Before: 1010 * sec, After: 1 * sec}},
			gaps:  []aribcaption.Gap{gapAt(10*time.Second, 5*time.Second)},
			want:  []aribcaption.Cue{{Start: 2 * time.Second, End: 35 * time.Second, Text: lastLine}},
		},
		{
			// 2 つ目の飛びは 90 秒で、記録した途切れた区間は 60 秒。
			name: "PTS が戻った後でも、飛んだ先が途切れた区間の終わりに合えば、PTS が続いているとする",
			captions: []ts.Caption{
				{PTS: 995 * sec, Packet: 50, Text: after, Cleared: true},
				{PTS: 996 * sec, Packet: 51, Text: "", Cleared: true},
			},
			base: 1000 * sec, ended: 10 * time.Minute,
			jumps: []ts.VideoJump{
				{BeforePacket: 19, Packet: 20, Before: 1100 * sec, After: 800 * sec},
				{BeforePacket: 39, Packet: 40, Before: 900 * sec, After: 990 * sec},
			},
			gaps: []aribcaption.Gap{gapAt(100*time.Second, 10*time.Second), gapAt(210*time.Second, time.Minute)},
			want: []aribcaption.Cue{{Start: 305 * time.Second, End: 306 * time.Second, Text: after}},
		},
		{
			name: "途切れた区間のそばで映像が長く欠けても、PTS が続いているので、区間の長さに置き換えない",
			captions: []ts.Caption{
				{PTS: 1402 * sec, Packet: 30, Text: after, Cleared: true},
				{PTS: 1403 * sec, Packet: 31, Text: "", Cleared: true},
			},
			base: 1000 * sec, ended: 10 * time.Minute,
			jumps: []ts.VideoJump{{BeforePacket: 19, Packet: 20, Before: 1100 * sec, After: 1400 * sec}},
			gaps:  []aribcaption.Gap{gapAt(110*time.Second, 5*time.Second)},
			want:  []aribcaption.Cue{{Start: 402 * time.Second, End: 403 * time.Second, Text: after}},
		},
		{
			// 2 つの途切れた区間の間の映像が短く、1 度に飛んだように見える。
			name: "2 つの途切れた区間をまとめて飛んでも、PTS が続いているので、1 つの区間の長さに置き換えない",
			captions: []ts.Caption{
				{PTS: 1412 * sec, Packet: 30, Text: after, Cleared: true},
				{PTS: 1413 * sec, Packet: 31, Text: "", Cleared: true},
			},
			base: 1000 * sec, ended: 10 * time.Minute,
			jumps: []ts.VideoJump{{BeforePacket: 19, Packet: 20, Before: 1100 * sec, After: 1410 * sec}},
			gaps:  []aribcaption.Gap{gapAt(100*time.Second, 10*time.Second), gapAt(110*time.Second, 5*time.Minute)},
			want:  []aribcaption.Cue{{Start: 412 * time.Second, End: 413 * time.Second, Text: after}},
		},
		{
			// インポートした録画の終わりは番組の終わりなので、映像がそれより後まであることがある。
			name: "途切れた区間の記録がなければ、飛んだ先がセグメントの終わりを過ぎても、PTS が続いているとする",
			captions: []ts.Caption{
				{PTS: 1402 * sec, Packet: 30, Text: after, Cleared: true},
				{PTS: 1403 * sec, Packet: 31, Text: "", Cleared: true},
			},
			base: 1000 * sec, ended: 5 * time.Minute,
			jumps: []ts.VideoJump{{BeforePacket: 19, Packet: 20, Before: 1290 * sec, After: 1400 * sec}},
			want:  []aribcaption.Cue{{Start: 402 * time.Second, End: 403 * time.Second, Text: after}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, aribcaption.BuildCues(tt.captions, tt.base, tt.lastVideo, recordedFrom, tt.offset, tt.ended, tt.jumps, tt.gaps))
		})
	}
}

package captionkeyword

import (
	"time"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/domain/match"
	"github.com/SlashNephy/kotatsu/internal/usecase/aribcaption"
)

// sceneLimit は、1 つの録画かチャンクの、1 つの種類の字幕で、字幕キーワードごとに残す場面の数の上限 (付録 A)。
// よく出る語で一覧が埋まらないようにする。検索で返す字幕の数と同じ値にする。
const sceneLimit = 20

// Scene は、語を含む字幕 1 つ。Start と End は、録画かチャンクの始まりからの時間。
type Scene struct {
	Start time.Duration
	End   time.Duration
	Text  string
	// Before と After は、前後の字幕の文。なければ空。
	Before string
	After  string
}

// FindScenes は、字幕 cues のうち matcher の語を含むものを、始まりの順に sceneLimit 件まで返す。cues は始まりの順に並べて渡す。
// 語は字幕の 1 つずつに照らすので、2 つの字幕にまたがる語には一致しない。
func FindScenes(matcher *match.TextMatcher, cues []aribcaption.Cue) []Scene {
	scenes := []Scene{}
	for i, cue := range cues {
		if len(scenes) == sceneLimit {
			break
		}
		if !matcher.Contains(domain.Normalize(cue.Text)) {
			continue
		}
		scene := Scene{Start: cue.Start, End: cue.End, Text: cue.Text, Before: "", After: ""}
		if i > 0 {
			scene.Before = cues[i-1].Text
		}
		if i+1 < len(cues) {
			scene.After = cues[i+1].Text
		}
		scenes = append(scenes, scene)
	}

	return scenes
}

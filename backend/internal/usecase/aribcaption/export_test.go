package aribcaption

import (
	"time"

	"github.com/SlashNephy/kotatsu/internal/lib/ts"
)

// Gap は gap をテストから使う。
type Gap = gap

// BuildCues は buildCues をテストから使う。録画は recordedFrom に始まり、セグメントはその offset 後に始まったものとする。
func BuildCues(
	captions []ts.Caption, base int64, lastVideoPTS *int64, recordedFrom time.Time, offset time.Duration, rewinds []ts.VideoRewind, gaps []Gap,
) []Cue {
	return buildCues(captions, &timeline{
		recordedFrom: recordedFrom, startedAt: recordedFrom.Add(offset), base: base, lastVideoPTS: lastVideoPTS, rewinds: rewinds, gaps: gaps,
	})
}

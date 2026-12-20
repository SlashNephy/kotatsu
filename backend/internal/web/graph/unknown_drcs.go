package graph

import (
	"context"
	"encoding/base64"
	"errors"
	"log/slog"

	"github.com/SlashNephy/kotatsu/internal/usecase/unknowndrcs"
	"github.com/SlashNephy/kotatsu/internal/web/graph/model"
)

// reportUnknownDRCS は、視聴の画面で出た、置き換えられなかった外字を集める (#2926)。誰の画面で出たかは残さない。
func (r *Resolver) reportUnknownDRCS(ctx context.Context, input []*model.DrcsGlyphInput) (bool, error) {
	if _, err := viewer(ctx); err != nil {
		return false, err
	}
	if len(input) > unknowndrcs.MaxReported {
		return false, NewError(CodeBadUserInput, "too many glyphs")
	}
	glyphs := make([]unknowndrcs.Glyph, 0, len(input))
	for _, item := range input {
		pattern, err := base64.StdEncoding.DecodeString(item.Pattern)
		if err != nil {
			return false, NewError(CodeBadUserInput, "invalid pattern")
		}
		glyph, err := unknowndrcs.NewGlyph(item.Width, item.Height, item.Depth, pattern)
		if errors.Is(err, unknowndrcs.ErrInvalidGlyph) {
			return false, NewError(CodeBadUserInput, err.Error())
		}
		if err != nil {
			return false, err
		}
		glyphs = append(glyphs, *glyph)
	}
	replacements, err := unknowndrcs.Replacements(ctx, r.db)
	if err != nil {
		return false, err
	}
	if err := unknowndrcs.Record(ctx, r.db, glyphs, nil, replacements, r.clock.Now()); err != nil {
		return false, err
	}

	return true, nil
}

// unknownDRCS は、集めた外字のうち、置き換えのテーブルで置き換えられないものを返す (#2926)。管理者だけが読める。
func (r *Resolver) unknownDRCS(ctx context.Context) ([]*model.UnknownDrcs, error) {
	if err := administer(ctx); err != nil {
		return nil, err
	}
	replacements, err := unknowndrcs.Replacements(ctx, r.db)
	if err != nil {
		return nil, err
	}
	collected, err := unknowndrcs.List(ctx, r.db, replacements)
	if err != nil {
		return nil, err
	}
	result := make([]*model.UnknownDrcs, 0, len(collected))
	for _, c := range collected {
		var recordingID *string
		if c.FirstRecordingID != nil {
			recordingID = new(GlobalID(recordingType, c.FirstRecordingID.String()))
		}
		result = append(result, &model.UnknownDrcs{
			Md5: c.MD5, Width: c.Width, Height: c.Height, Depth: c.Depth, Pattern: base64.StdEncoding.EncodeToString(c.Pattern),
			Occurrences: int(c.Occurrences), FirstSeenAt: c.FirstSeenAt, LastSeenAt: c.LastSeenAt, FirstRecordingID: recordingID,
		})
	}

	return result, nil
}

// forgetRegisteredDRCS は、外字の置き換えのテーブルの変更 changes で登録した外字を、集めた外字から消す (#2926)。消した外字は残す。
// 消せなければ、警告を残す。一覧は、テーブルで置き換えられる外字を出さないので、消せなくても登録した外字は出ない。
func (r *Resolver) forgetRegisteredDRCS(ctx context.Context, changes map[string]*string) {
	registered := []string{}
	for md5, text := range changes {
		if text != nil {
			registered = append(registered, md5)
		}
	}
	if err := unknowndrcs.Forget(ctx, r.db, registered); err != nil {
		r.logger.WarnContext(ctx, "failed to forget the registered DRCS glyphs", slog.Any("error", err))
	}
}

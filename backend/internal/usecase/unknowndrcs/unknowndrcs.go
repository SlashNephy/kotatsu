// Package unknowndrcs は、置き換える文字を引けなかった字幕と文字スーパーの外字を集め、管理者がまとめて登録できるようにする
// (設計書 7.4、#2926)。字幕の文の取り出し (#2217) と、視聴の画面が送った外字を集める。
package unknowndrcs

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math/bits"
	"slices"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/lib/drcstable"
	"github.com/SlashNephy/kotatsu/internal/lib/ts"
	"github.com/SlashNephy/kotatsu/internal/usecase/settings"
)

const (
	// MaxStored は、集めて持っておく外字の数の上限。録画で見つけたものと、画面で出ただけのもののそれぞれで、最後に出た日時の新しいものから残す。
	// 分けるのは、画面から多く送られても、録画で見つけた外字を押し出さないためである。
	MaxStored = 2000
	// MaxReported は、画面が 1 回に送れる外字の数の上限。
	MaxReported = 20
	// maxSize は、外字の画像の幅と高さの上限 (画素)。字幕の外字は 36 画素四方ほどまでである。
	maxSize = 64
)

// ErrInvalidGlyph は、画面が送った外字の画像が正しくないことを表す。
var ErrInvalidGlyph = errors.New("invalid DRCS glyph")

// Database は、トランザクションで書き込む DB。*pgxpool.Pool が満たす。
type Database interface {
	sqlc.DBTX
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Glyph は、置き換える文字を引けなかった外字。
type Glyph = ts.DRCSGlyph

// NewGlyph は、画面が送った外字の画像から Glyph を作る。MD5 は、画面の値を信じず、画素の並びから求める。
// depth は、階調の数 (2 か 4)。画素の並びは、端数のバイトを含む長さか、除いた長さ (aribb24.js の持ち方) にする。
// 幅と高さが 1〜64 画素でないか、階調の数が 2 か 4 でないか、画素の並びの長さが合わなければ ErrInvalidGlyph を返す。
func NewGlyph(width, height, depth int, pattern []byte) (*Glyph, error) {
	if !validShape(width, height, depth) {
		return nil, fmt.Errorf("%w: the size or depth is out of range", ErrInvalidGlyph)
	}
	// aribb24.js は、画素のビット数がバイトの区切りにそろわないとき、端数のバイトを除いて画像を持つので、その長さも受け付け、0 で埋める。
	full := ts.DRCSPatternLength(width, height, depth)
	trimmed := width * height * bits.Len(uint(depth-1)) / 8
	if len(pattern) != full && len(pattern) != trimmed {
		return nil, fmt.Errorf("%w: the pattern length does not match the size", ErrInvalidGlyph)
	}
	padded := make([]byte, full)
	copy(padded, pattern)
	digests := ts.DRCSDigests(padded, width, height, depth)

	return &Glyph{MD5: digests[0], Width: width, Height: height, Depth: depth, Pattern: padded}, nil
}

// validShape は、幅と高さが 1〜64 画素で、階調の数が 2 か 4 かを返す。字幕の外字は、2 階調か 4 階調で、36 画素四方ほどまでである。
func validShape(width, height, depth int) bool {
	return width >= 1 && width <= maxSize && height >= 1 && height <= maxSize && (depth == 2 || depth == 4)
}

// valid は、glyph を集めてよいかを返す。字幕の文の取り出しで読んだ外字にも、画面が送った外字と同じ決まりを当てる。
func valid(glyph *Glyph) bool {
	return validShape(glyph.Width, glyph.Height, glyph.Depth) && len(glyph.Pattern) == ts.DRCSPatternLength(glyph.Width, glyph.Height, glyph.Depth)
}

// Record は、置き換える文字を引けなかった外字 glyphs を足す。recordingID は、字幕の文の取り出しで見つけた録画で、画面が送った外字は nil。
// 置き換えのテーブル replacements で置き換えられる外字 (変形した画像の MD5 で当たるものを含む) は足さない。
// 画面は、テーブルを読み直す前に出た外字を送ることがあるからである。足した後、MaxStored を超えた古いものを消す。
func Record(ctx context.Context, db Database, glyphs []Glyph, recordingID *uuid.UUID, replacements map[string]string, now time.Time) error {
	// 決まりに合わない外字 (16 階調の外字や、壊れた定義) は集めない。同じ外字は 1 回と数え、行をロックする順を MD5 の順にそろえる。
	// 順をそろえないと、重なる外字を逆の順に足す 2 つの呼び出しが、互いのロックを待ち続ける。
	byMD5 := map[string]Glyph{}
	for _, glyph := range Unknown(glyphs, replacements) {
		if valid(&glyph) {
			byMD5[glyph.MD5] = glyph
		}
	}
	if len(byMD5) == 0 {
		return nil
	}
	unknown := make([]Glyph, 0, len(byMD5))
	for _, key := range slices.Sorted(maps.Keys(byMD5)) {
		unknown = append(unknown, byMD5[key])
	}

	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		q := sqlc.New(tx)
		for _, glyph := range unknown {
			if err := q.UpsertUnknownDRCS(ctx, sqlc.UpsertUnknownDRCSParams{
				Md5: glyph.MD5, Width: int16(glyph.Width), Height: int16(glyph.Height), Depth: int16(glyph.Depth), //nolint:gosec // G115: 大きさは valid で確認した。
				Pattern: glyph.Pattern, Now: now, RecordingID: recordingID,
			}); err != nil {
				return fmt.Errorf("failed to record an unknown DRCS glyph: %w", err)
			}
		}
		if _, err := q.PruneUnknownDRCS(ctx, MaxStored); err != nil {
			return fmt.Errorf("failed to prune the unknown DRCS glyphs: %w", err)
		}

		return nil
	})
}

// Replacements は、外字の置き換えのテーブルを返す。字幕の文の取り出しと同じく、既定のテーブルに管理者の登録を重ねる (設計書 7.4)。
// 既定のテーブルを作らずにビルドした本体 (テストや E2E のビルド) では、管理者の登録だけを使う。
func Replacements(ctx context.Context, db sqlc.DBTX) (map[string]string, error) {
	system, err := settings.Load(ctx, db)
	if err != nil {
		return nil, err
	}
	defaults, err := drcstable.Default()
	if errors.Is(err, drcstable.ErrNotGenerated) {
		defaults = map[string]string{}
	} else if err != nil {
		return nil, err
	}

	return drcstable.Merge(defaults, system.DRCSReplacements), nil
}

// Unknown は、glyphs のうち、置き換えのテーブル replacements で置き換えられないもの (変形した画像の MD5 でも当たらないもの) を返す。
func Unknown(glyphs []Glyph, replacements map[string]string) []Glyph {
	unknown := []Glyph{}
	for _, glyph := range glyphs {
		replaced := slices.ContainsFunc(ts.DRCSDigests(glyph.Pattern, glyph.Width, glyph.Height, glyph.Depth), func(digest string) bool {
			return replacements[digest] != ""
		})
		if !replaced {
			unknown = append(unknown, glyph)
		}
	}

	return unknown
}

// Collected は、集めた外字 1 つ。
type Collected struct {
	Glyph

	// Occurrences は、出た回数。
	Occurrences int64
	// FirstSeenAt と LastSeenAt は、初めて出た日時と、最後に出た日時。
	FirstSeenAt time.Time
	LastSeenAt  time.Time
	// FirstRecordingID は、字幕の文の取り出しで初めて見つけた録画。画面で出たものは nil。
	FirstRecordingID *uuid.UUID
}

// List は、集めた外字のうち、置き換えのテーブル replacements で置き換えられないものを、出た回数の多い順に返す。
// 集めた後に、既定のテーブルが更新されたり、ほかの外字の登録で変形した画像が当たるようになったりしたものは除く。
func List(ctx context.Context, db sqlc.DBTX, replacements map[string]string) ([]*Collected, error) {
	rows, err := sqlc.New(db).ListUnknownDRCS(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list the unknown DRCS glyphs: %w", err)
	}
	collected := []*Collected{}
	for _, row := range rows {
		glyph := Glyph{MD5: row.Md5, Width: int(row.Width), Height: int(row.Height), Depth: int(row.Depth), Pattern: row.Pattern}
		if len(Unknown([]Glyph{glyph}, replacements)) == 0 {
			continue
		}
		collected = append(collected, &Collected{
			Glyph: glyph, Occurrences: row.Occurrences, FirstSeenAt: row.FirstSeenAt, LastSeenAt: row.LastSeenAt, FirstRecordingID: row.FirstRecordingID,
		})
	}

	return collected, nil
}

// Forget は、登録した外字 md5s を、集めた外字から消す。
func Forget(ctx context.Context, db sqlc.DBTX, md5s []string) error {
	if len(md5s) == 0 {
		return nil
	}
	if err := sqlc.New(db).DeleteUnknownDRCS(ctx, md5s); err != nil {
		return fmt.Errorf("failed to delete the unknown DRCS glyphs: %w", err)
	}

	return nil
}

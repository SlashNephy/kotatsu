// Package capture は、視聴画面で撮ったキャプチャを、サーバーに残す (設計書 7.5、#908)。
//
// キャプチャは、撮ったユーザーだけのものとする。画像はデータディレクトリの「captures/ユーザーの ID/キャプチャの ID.png」に置き、
// 撮った場面の情報 (サービス名、番組名、放送時刻、録画と再生位置、字幕の文) は captures の行に持つ。
// 枚数の上限は設けず、録画を消してもキャプチャは残す。データディレクトリの空き容量が少ない間は、新しいキャプチャを受け付けない。
package capture

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/query"
	"github.com/SlashNephy/kotatsu/internal/usecase/auth"
	"github.com/SlashNephy/kotatsu/internal/usecase/settings"
)

var _ auth.UserDataEraser = new(Captures)

// maxLibraryFileBytes は、キャプチャに残すライブラリの名前、パス、ファイルの ID のそれぞれの長さの上限 (バイト、#2931)。
const maxLibraryFileBytes = 4096

const (
	// DefaultMaxImageBytes は、受け付ける画像の大きさの上限の既定値。画面は 1920x1080 の PNG を送り、1 枚は数百 KB から数 MB ほど。
	DefaultMaxImageBytes = 20 << 20
	// maxServiceNameBytes、maxProgramNameBytes、maxCaptionBytes は、撮った場面の情報の長さの上限。
	// どれも放送から取った文字なので、普通はこれよりずっと短い。
	maxServiceNameBytes = 1 << 10
	maxProgramNameBytes = 4 << 10
	maxCaptionBytes     = 64 << 10
)

// pngSignature は、PNG のファイルの先頭の 8 バイト。
const pngSignature = "\x89PNG\r\n\x1a\n"

var (
	// ErrUnavailable は、データディレクトリを設定していないので、キャプチャを残せないことを表す。
	ErrUnavailable = errors.New("captures are unavailable because the data directory is not configured")
	// ErrInvalidImage は、画像が PNG でないことを表す。
	ErrInvalidImage = errors.New("the capture image is not a PNG")
	// ErrTooLarge は、画像が大きすぎることを表す。
	ErrTooLarge = errors.New("the capture image is too large")
	// ErrInsufficientStorage は、データディレクトリの空き容量が少ないので、キャプチャを残せないことを表す。
	ErrInsufficientStorage = errors.New("the data directory does not have enough free space to keep captures")
	// ErrInvalidMetadata は、撮った場面の情報が足りないか、長すぎることを表す。
	ErrInvalidMetadata = errors.New("invalid capture metadata")
	// ErrNotFound は、キャプチャがないか、ほかのユーザーのものであることを表す。
	ErrNotFound = errors.New("capture not found")
	// errInsertUnknown は、キャプチャの行を記録できたかどうかが分からないことを表す。
	errInsertUnknown = errors.New("the outcome of the insert is unknown")
)

const (
	// insertTimeout は、キャプチャの行を 1 回記録する時間の上限。記録し直すときと、記録した行を読むときも、それぞれこの時間で打ち切る。
	insertTimeout = 10 * time.Second
	// pgUniqueViolation は、一意制約に反したときの PostgreSQL のエラーコード。
	pgUniqueViolation = "23505"
)

// Upload は、残すキャプチャ。
type Upload struct {
	ServiceName string
	// ProgramName は、番組名。番組が分からなければ nil。
	ProgramName *string
	// Caption は、撮ったときに出ていた字幕の文。出ていなければ nil。
	Caption *string
	// RecordingID と Position は、録画で撮ったときの録画と、録画の始まりからの再生位置。録画でなければ nil。
	RecordingID *uuid.UUID
	Position    *time.Duration
	// LibraryFile は、ライブラリのファイルで撮ったときのファイル (#2931)。そのときの Position は、ファイルの再生の 0 秒からの位置。
	LibraryFile *domain.CaptureLibraryFile
	// BroadcastAt は、撮った場面の放送時刻。TakenAt は、撮った時刻 (端末の時計)。
	BroadcastAt time.Time
	TakenAt     time.Time
	// Image は、PNG の画像。画面が番組情報を書き込んだもの (#458) を、そのまま残す。
	Image []byte
}

// Captures は、キャプチャを残し、消す。
type Captures struct {
	store         *kago.Store
	clock         clock.Clock
	logger        *slog.Logger
	maxImageBytes int
}

// New は Captures を返す。store は、このインスタンスにマウントしたデータディレクトリを持つもの。
// maxImageBytes が 0 以下なら DefaultMaxImageBytes にする。
func New(store *kago.Store, clk clock.Clock, logger *slog.Logger, maxImageBytes int) *Captures {
	if maxImageBytes <= 0 {
		maxImageBytes = DefaultMaxImageBytes
	}

	return &Captures{store: store, clock: clk, logger: logger, maxImageBytes: maxImageBytes}
}

// MaxImageBytes は、受け付ける画像の大きさの上限を返す。
func (c *Captures) MaxImageBytes() int {
	return c.maxImageBytes
}

// Available は、このインスタンスでキャプチャを残せるか (データディレクトリを設定してあるか) を返す。
func (c *Captures) Available() bool {
	return c.store.HasDataDir()
}

// Save は、ユーザー userID のキャプチャ upload を残し、残したものを返す。
// 画像はデータディレクトリに書いてから行を記録する。記録できなければ、書いた画像を消す。
// 記録できたかどうかが分からなければ、画像を消さずにエラーを返す。画像だけを消すと、一覧に開けないキャプチャが残るためである。
// 画像を書いた後の空き容量が、全体の設定 (captureMinFreeBytes) を下回るなら、残さずに ErrInsufficientStorage を返す。
// 録画が見つからなければ (撮った後に消されたなど)、録画の参照と再生位置を持たずに残す。
func (c *Captures) Save(ctx context.Context, db sqlc.DBTX, userID uuid.UUID, upload *Upload) (*domain.Capture, error) {
	if !c.Available() {
		return nil, ErrUnavailable
	}
	if err := c.validate(upload); err != nil {
		return nil, err
	}
	if err := c.checkFreeSpace(ctx, db, len(upload.Image)); err != nil {
		return nil, err
	}
	captureID := id.New()
	location := kago.CaptureLocation(userID, captureID)
	if err := c.store.WriteFile(location.PoolID, location.Path, upload.Image); err != nil {
		return nil, fmt.Errorf("failed to write the capture image: %w", err)
	}
	var position *int64
	if upload.Position != nil {
		position = new(upload.Position.Milliseconds())
	}
	programName := ""
	if upload.ProgramName != nil {
		programName = *upload.ProgramName
	}
	caption := ""
	if upload.Caption != nil {
		caption = *upload.Caption
	}
	params := sqlc.InsertCaptureParams{
		ID:                    captureID,
		UserID:                userID,
		PositionMs:            position,
		ServiceName:           upload.ServiceName,
		ProgramName:           upload.ProgramName,
		ServiceNameNormalized: domain.Normalize(upload.ServiceName),
		ProgramNameNormalized: domain.Normalize(programName),
		Caption:               upload.Caption,
		CaptionNormalized:     new(domain.Normalize(caption)),
		BroadcastAt:           upload.BroadcastAt,
		TakenAt:               upload.TakenAt,
		Size:                  int64(len(upload.Image)),
		Now:                   c.clock.Now(),
		RecordingID:           upload.RecordingID,
		LibraryName:           nil,
		LibraryPath:           nil,
		LibraryFileID:         nil,
	}
	if file := upload.LibraryFile; file != nil {
		params.LibraryName, params.LibraryPath, params.LibraryFileID = &file.Library, &file.Path, &file.FileID
	}
	row, err := c.insert(ctx, db, &params)
	if errors.Is(err, errInsertUnknown) {
		return nil, fmt.Errorf("failed to insert the capture: %w", err)
	}
	if err != nil {
		if removeErr := c.store.Remove(location.PoolID, location.Path, uuid.Nil()); removeErr != nil {
			c.logger.WarnContext(ctx, "failed to remove the capture image after the insert failed",
				slog.String("path", location.Path), slog.Any("error", removeErr))
		}

		return nil, fmt.Errorf("failed to insert the capture: %w", err)
	}

	return query.CaptureFromRow(&row), nil
}

// Delete は、ユーザー userID のキャプチャ captureID を消す。なければ (ほかのユーザーのものも) ErrNotFound を返す。
// 行を消してから画像を消す。画像を消せなくても、行は戻さない。残った画像は、DB にないファイルとして、
// 管理者が保存先の画面から消せる (設計書 5.6)。行を残して画像だけを消すと、一覧に開けないキャプチャが残るためである。
func (c *Captures) Delete(ctx context.Context, db sqlc.DBTX, userID, captureID uuid.UUID) error {
	// データディレクトリのないインスタンスで行だけを消すと、画像が残り続けるので、消さない。
	if !c.Available() {
		return ErrUnavailable
	}
	row, err := sqlc.New(db).DeleteCapture(ctx, sqlc.DeleteCaptureParams{ID: captureID, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("failed to delete the capture: %w", err)
	}
	location := kago.CaptureLocation(row.UserID, row.ID)
	if err := c.store.Remove(location.PoolID, location.Path, uuid.Nil()); err != nil {
		c.logger.WarnContext(ctx, "failed to remove the capture image", slog.String("path", location.Path), slog.Any("error", err))
	}

	return nil
}

// PrepareUserErasure は、消すユーザーのキャプチャの画像の場所を読み、ユーザーを消した後に画像を消す関数を返す (#1382)。
// 行は外部キーで消える。画像を消せなくても、ユーザーの削除は戻さない。残った画像は、DB にないファイルとして、管理者が保存先の画面から消せる (設計書 5.6)。
func (c *Captures) PrepareUserErasure(ctx context.Context, tx pgx.Tx, userID uuid.UUID) (func(context.Context), error) {
	captureIDs, err := sqlc.New(tx).ListCaptureIDsOfUser(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("failed to list the captures of the user: %w", err)
	}

	return func(ctx context.Context) {
		if !c.Available() {
			if len(captureIDs) > 0 {
				c.logger.WarnContext(ctx, "cannot remove the capture images because the data directory is not configured", slog.Int("count", len(captureIDs)))
			}

			return
		}
		for _, captureID := range captureIDs {
			location := kago.CaptureLocation(userID, captureID)
			if err := c.store.Remove(location.PoolID, location.Path, uuid.Nil()); err != nil {
				c.logger.WarnContext(ctx, "failed to remove the capture image", slog.String("path", location.Path), slog.Any("error", err))
			}
		}
	}, nil
}

// insert は、キャプチャの行を記録し、記録した行を返す。
// 記録した後に接続が切れてもエラーになるので、結果が分からなければ、同じ ID でもう一度記録する。
// 行を読んで確認すると、サーバーがまだ記録している途中のときに、記録できていないと取り違える。
// 記録し直すと、主キーの一意制約が、途中の記録が終わるのを待つ。重複のエラーになれば、記録できている。
// やり直しも失敗したら、1 回目が記録したかは分からないままなので、errInsertUnknown を返す。
// 要求が取り消されると、サーバーで記録している途中に接続を閉じ、結果が分からなくなるので、取り消しを引き継がない。
func (c *Captures) insert(ctx context.Context, db sqlc.DBTX, params *sqlc.InsertCaptureParams) (sqlc.Capture, error) {
	row, err := tryInsert(ctx, db, params)
	if err == nil || rejected(err) {
		return row, err
	}
	c.logger.WarnContext(ctx, "failed to learn the outcome of the capture insert; trying again", slog.Any("error", err))
	row, retryErr := tryInsert(ctx, db, params)
	if pgErr, ok := errors.AsType[*pgconn.PgError](retryErr); ok && pgErr.Code == pgUniqueViolation {
		lookupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), insertTimeout)
		defer cancel()
		row, retryErr = sqlc.New(db).GetCapture(lookupCtx, sqlc.GetCaptureParams{ID: params.ID, UserID: params.UserID})
	}
	if retryErr != nil {
		return row, fmt.Errorf("%w: %w", errInsertUnknown, errors.Join(err, retryErr))
	}

	return row, nil
}

// tryInsert は、キャプチャの行を 1 回だけ記録する。ctx の取り消しは引き継がず、insertTimeout で打ち切る。
func tryInsert(ctx context.Context, db sqlc.DBTX, params *sqlc.InsertCaptureParams) (sqlc.Capture, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), insertTimeout)
	defer cancel()

	return sqlc.New(db).InsertCapture(ctx, *params)
}

// rejected は、INSERT のエラー err が、DB が記録しなかったと分かるものかどうかを返す。
// 値の誤り (クラス 22)、制約の違反 (23)、文の誤り (42) は、記録する前にだけ起こる。
// 接続の切断や DB の停止のエラーは、DB や接続プーラーが、記録した後にも返す。
func rejected(err error) bool {
	pgErr, ok := errors.AsType[*pgconn.PgError](err)

	return ok && (strings.HasPrefix(pgErr.Code, "22") || strings.HasPrefix(pgErr.Code, "23") || strings.HasPrefix(pgErr.Code, "42"))
}

// checkFreeSpace は、size バイトの画像を書いても、データディレクトリに、全体の設定で決めた空きが残るかを確認する (#2826)。
// データディレクトリには録画のサムネイルやインデックスも置くので、キャプチャだけで使い切らないようにする。
// 空き容量を取得できない OS もあるので、取得できなければ、確認せずに受け付ける。
func (c *Captures) checkFreeSpace(ctx context.Context, db sqlc.DBTX, size int) error {
	system, err := settings.Load(ctx, db)
	if err != nil {
		return err
	}
	if system.CaptureMinFreeBytes <= 0 {
		return nil
	}
	free, err := c.store.DataDirFreeSpace()
	if err != nil {
		c.logger.WarnContext(ctx, "failed to check the free space before saving a capture", slog.Any("error", err))

		return nil
	}
	if free < uint64(max(system.CaptureMinFreeBytes, 0))+uint64(max(size, 0)) {
		return fmt.Errorf("%w: %d bytes are free", ErrInsufficientStorage, free)
	}

	return nil
}

// validLibraryFile は、キャプチャを撮ったライブラリのファイルの項目が、どれも空でなく、長すぎない文字列かどうかを返す。nil なら true。
func validLibraryFile(file *domain.CaptureLibraryFile) bool {
	if file == nil {
		return true
	}
	for _, value := range []string{file.Library, file.Path, file.FileID} {
		if value == "" || len(value) > maxLibraryFileBytes || !utf8.ValidString(value) || strings.ContainsRune(value, 0) {
			return false
		}
	}

	return true
}

// validate は、残すキャプチャの情報と画像を確認する。
func (c *Captures) validate(upload *Upload) error {
	if len(upload.Image) > c.maxImageBytes {
		return fmt.Errorf("%w: %d bytes (at most %d)", ErrTooLarge, len(upload.Image), c.maxImageBytes)
	}
	if !bytes.HasPrefix(upload.Image, []byte(pngSignature)) {
		return ErrInvalidImage
	}
	if strings.TrimSpace(upload.ServiceName) == "" {
		return fmt.Errorf("%w: the service name is required", ErrInvalidMetadata)
	}
	for _, text := range []struct {
		name  string
		value *string
		limit int
	}{
		{name: "service name", value: &upload.ServiceName, limit: maxServiceNameBytes},
		{name: "program name", value: upload.ProgramName, limit: maxProgramNameBytes},
		{name: "caption", value: upload.Caption, limit: maxCaptionBytes},
	} {
		if text.value == nil {
			continue
		}
		if len(*text.value) > text.limit || !utf8.ValidString(*text.value) || strings.ContainsRune(*text.value, 0) {
			return fmt.Errorf("%w: the %s is too long or not valid text", ErrInvalidMetadata, text.name)
		}
	}
	if upload.BroadcastAt.IsZero() || upload.TakenAt.IsZero() {
		return fmt.Errorf("%w: the broadcast time and the time taken are required", ErrInvalidMetadata)
	}
	if upload.Position != nil && (*upload.Position < 0 || (upload.RecordingID == nil && upload.LibraryFile == nil)) {
		return fmt.Errorf("%w: the position must be non-negative and comes with a recording or a library file", ErrInvalidMetadata)
	}
	if upload.RecordingID != nil && upload.LibraryFile != nil {
		return fmt.Errorf("%w: a capture comes with either a recording or a library file", ErrInvalidMetadata)
	}
	if !validLibraryFile(upload.LibraryFile) {
		return fmt.Errorf("%w: the library file is too long or not valid text", ErrInvalidMetadata)
	}

	return nil
}

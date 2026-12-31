package epgstation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/riverqueue/river"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/domain/episode"
	"github.com/SlashNephy/kotatsu/internal/domain/match"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/notify"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/usecase/analysis"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/reserve"
	"github.com/SlashNephy/kotatsu/internal/usecase/rule"
)

const (
	// importSource は、import_sources に記録するインポート元のソフトの名前。
	importSource = "epgstation"
	// mirakurunIDBase は、Mirakurun の ID の桁の区切り。番組の ID は「サービスの ID × 100000 + eventId」になる。
	mirakurunIDBase = 100000
	// maxRuleNameLength は、ルールの名前の上限 (Kotatsu のルールの名前の上限と同じ)。
	maxRuleNameLength = 200
	// maxKeywordLength は、キーワードの長さの上限 (Kotatsu のルールの条件の上限と同じ)。
	maxKeywordLength = 1000
	// maxExcludeWords は、除外キーワードの語の数の上限。語の並べ方をすべて書くので、語が増えると正規表現が長くなりすぎる。
	maxExcludeWords = 3
	// maxNotedKeywordLength は、メモに残すキーワードの長さの上限。メモの長さの上限を超えると、ルールをインポートできない。
	maxNotedKeywordLength = 200
	// maxDuplicateWindowDays は、重複を避ける期間の上限 (Kotatsu のルールの上限と同じ)。
	maxDuplicateWindowDays = 3650
	// hoursPerDay は、1 日の時間の数。
	hoursPerDay = 24
	// pgUniqueViolation は、一意制約の違反を表す PostgreSQL のエラーコード。
	pgUniqueViolation = "23505"
)

//go:generate go tool go-enum --values --nocomments

// Kind は、インポートするデータの種類。import_sources の kind に記録する。
//
// ENUM(
// rule // ルール。
// reserve // 手動予約。
// recorded // 録画済みの番組。
// recorded_history // 重複の回避に使う録画履歴。
// )
type Kind string

// ApplyOptions は、インポートの条件。
type ApplyOptions struct {
	// Pools は、EPGStation の録画の保存先ディレクトリの名前から、Kotatsu のプール ID への対応。
	Pools map[string]string
	// UserID は、インポートしたルールと予約を作ったことにするユーザー。
	UserID uuid.UUID
	// Instance は、同じ種類のインポート元が 2 つ以上あるときに見分ける名前 (#3300)。付けなければ空。
	Instance string
}

// Result はインポートの結果。
type Result struct {
	// Imported は、種類ごとの、インポートした数。
	Imported map[Kind]int
	// AlreadyImported は、種類ごとの、前にインポートしていたので飛ばした数。
	AlreadyImported map[Kind]int
	// Skipped は、インポートできなかったデータと、その理由。
	Skipped []*Skipped
	// Mismatched は、前に同じ ID でインポートしたものと、局か開始が違うので、インポートしなかったデータ。AlreadyImported にも数える。
	Mismatched []*Mismatched
}

// Skipped は、インポートできなかったデータ。
type Skipped struct {
	Kind     Kind
	SourceID int64
	Reason   string
}

// Mismatched は、前に同じ ID でインポートしたものと、局か開始が違うデータ。別のインポート元のデータとみられる (#3300)。
type Mismatched struct {
	Kind     Kind
	SourceID int64
}

// identity は、同じ ID のデータが、前にインポートしたものと同じかを見分けるのに使う項目。Kotatsu で変えられないものだけを使う。
type identity struct {
	serviceID int64
	// startAt は、録画と録画履歴の開始。予約では使わない。
	startAt time.Time
	// eventID は、番組予約のイベント ID。ほかでは nil。
	eventID *int64
}

// skipError は、そのデータをインポートせずに次へ進むことを表す。Error は飛ばした理由を返す。
type skipError struct {
	reason string
}

var _ error = new(skipError)

func (e *skipError) Error() string {
	return e.reason
}

func skip(format string, args ...any) error {
	return &skipError{reason: fmt.Sprintf(format, args...)}
}

// Importer は、読み取った EPGStation のデータを Kotatsu に書き込む。
type Importer struct {
	clock        clock.Clock
	rules        *rule.Rules
	reservations *reserve.Reservations
	inserter     analysis.Inserter
}

// NewImporter は Importer を作る。inserter は、インポートした録画を解析するジョブを投入する。
func NewImporter(clk clock.Clock, recorder audit.Recorder, inserter analysis.Inserter) *Importer {
	return &Importer{
		clock: clk, rules: rule.NewRules(clk, recorder), reservations: reserve.NewReservations(clk, recorder), inserter: inserter,
	}
}

// Database は、インポートに使う DB。*pgxpool.Pool が満たす。
type Database interface {
	sqlc.DBTX
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Apply は、snapshot を Kotatsu にインポートする。
// データごとに 1 つのトランザクションで書き込み、インポートしたことを import_sources に記録する。
// 前にインポートしたデータは飛ばすので、何度実行しても同じものを二重に作らない。
func (im *Importer) Apply(ctx context.Context, db Database, snapshot *Snapshot, opts *ApplyOptions) (*Result, error) {
	serviceIDs, err := sqlc.New(db).ListServiceIDs(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list services: %w", err)
	}
	a := &applier{
		importer: im,
		db:       db,
		opts:     opts,
		actor:    audit.User(opts.UserID),
		services: map[int64]bool{},
		tags:     map[int64]string{},
		result:   &Result{Imported: map[Kind]int{}, AlreadyImported: map[Kind]int{}, Skipped: []*Skipped{}, Mismatched: []*Mismatched{}},
	}
	for _, serviceID := range serviceIDs {
		a.services[serviceID] = true
	}
	for _, tag := range snapshot.Tags {
		a.tags[tag.ID] = tag.Name
	}

	for _, r := range snapshot.Rules {
		if err := a.apply(ctx, KindRule, r.ID, nil, func(tx pgx.Tx) (uuid.UUID, error) { return a.rule(ctx, tx, r) }); err != nil {
			return nil, err
		}
	}
	for _, r := range snapshot.ManualReserves {
		if err := a.apply(ctx, KindReserve, r.ID, reserveIdentity(r), func(tx pgx.Tx) (uuid.UUID, error) { return a.reserve(ctx, tx, r) }); err != nil {
			return nil, err
		}
	}
	for _, r := range snapshot.Recordings {
		if err := a.apply(ctx, KindRecorded, r.ID, &identity{serviceID: r.ChannelID, startAt: r.StartAt, eventID: nil}, func(tx pgx.Tx) (uuid.UUID, error) { return a.recordingAndPublish(ctx, tx, r) }); err != nil {
			return nil, err
		}
	}
	for _, h := range snapshot.Histories {
		if err := a.apply(ctx, KindRecordedHistory, h.ID, &identity{serviceID: h.ChannelID, startAt: h.EndAt, eventID: nil}, func(tx pgx.Tx) (uuid.UUID, error) { return a.history(ctx, tx, h) }); err != nil {
			return nil, err
		}
	}

	return a.result, nil
}

// reserveIdentity は、手動予約を見分ける項目を返す。番組予約のサービスは、予約を作るとき (createReservation) と同じく、番組の ID から求める。
func reserveIdentity(r *Reserve) *identity {
	want := &identity{serviceID: r.ChannelID, startAt: r.StartAt, eventID: nil}
	if !r.IsTimeSpecified && r.ProgramID != nil {
		want.serviceID, want.eventID = *r.ProgramID/mirakurunIDBase, new(*r.ProgramID%mirakurunIDBase)
	}

	return want
}

// applier は、1 回のインポートの状態を持つ。
type applier struct {
	importer *Importer
	db       Database
	opts     *ApplyOptions
	actor    *audit.Actor
	// services は、Kotatsu にあるサービスの ID の集合。
	services map[int64]bool
	// tags は、EPGStation のタグの ID から名前への対応。
	tags   map[int64]string
	result *Result
}

// errAlreadyImported は、前にインポートしたデータであることを表す。トランザクションを巻き戻すのに使う。
var errAlreadyImported = errors.New("already imported")

// apply は、1 つのデータを 1 つのトランザクションでインポートする。create が作った行の ID を import_sources に記録する。
// create が skipError を返したら、巻き戻して理由を結果に残し、次へ進む。
func (a *applier) apply(ctx context.Context, kind Kind, sourceID int64, want *identity, create func(tx pgx.Tx) (uuid.UUID, error)) error {
	err := pgx.BeginFunc(ctx, a.db, func(tx pgx.Tx) error {
		q := sqlc.New(tx)
		imported, err := q.GetImportedTarget(ctx, sqlc.GetImportedTargetParams{Source: importSource, Instance: a.opts.Instance, Kind: string(kind), SourceID: sourceID})
		switch {
		case err == nil:
			if err := a.checkMismatch(ctx, q, kind, sourceID, imported, want); err != nil {
				return err
			}

			return errAlreadyImported
		case !errors.Is(err, pgx.ErrNoRows):
			return fmt.Errorf("failed to look up the imported %s %d: %w", kind, sourceID, err)
		}

		targetID, err := create(tx)
		if err != nil {
			return err
		}
		err = q.InsertImportSource(ctx, sqlc.InsertImportSourceParams{
			Source: importSource, Instance: a.opts.Instance, Kind: string(kind), SourceID: sourceID, TargetID: targetID, Now: a.importer.clock.Now(),
		})
		if err != nil {
			return fmt.Errorf("failed to record the imported %s %d: %w", kind, sourceID, err)
		}

		return nil
	})
	switch {
	case err == nil:
		a.result.Imported[kind]++
	case errors.Is(err, errAlreadyImported):
		a.result.AlreadyImported[kind]++
	case isSkip(err):
		a.result.Skipped = append(a.result.Skipped, &Skipped{Kind: kind, SourceID: sourceID, Reason: err.Error()})
	default:
		return fmt.Errorf("failed to import %s %d: %w", kind, sourceID, err)
	}

	return nil
}

// checkMismatch は、前にインポートして作った行 targetID が、同じ ID のデータ want と別のものなら、結果に残す。
// ルールは、どの項目も Kotatsu で変えられるので、比較しない (want が nil)。
func (a *applier) checkMismatch(ctx context.Context, q *sqlc.Queries, kind Kind, sourceID int64, targetID uuid.UUID, want *identity) error {
	if want == nil {
		return nil
	}
	differs, err := q.ImportedTargetDiffers(ctx, sqlc.ImportedTargetDiffersParams{
		TargetID: targetID, ServiceID: want.serviceID, StartAt: want.startAt, EventID: want.eventID,
	})
	if err != nil {
		return fmt.Errorf("failed to compare the imported %s %d: %w", kind, sourceID, err)
	}
	if differs {
		a.result.Mismatched = append(a.result.Mismatched, &Mismatched{Kind: kind, SourceID: sourceID})
	}

	return nil
}

// isSkip は、err が、そのデータだけをインポートせずに済ませてよいエラーかどうかを返す。
// Kotatsu の検証に通らないデータや、EPG にない番組の予約は、インポートを止めずに飛ばす。
func isSkip(err error) bool {
	if pgErr := (*pgconn.PgError)(nil); errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolation {
		return true
	}

	if _, ok := errors.AsType[*skipError](err); ok {
		return true
	}

	return errors.Is(err, rule.ErrInvalidRule) ||
		errors.Is(err, match.ErrInvalidConditions) ||
		errors.Is(err, domain.ErrInvalidReservation) ||
		errors.Is(err, reserve.ErrInvalidSettings) ||
		errors.Is(err, reserve.ErrProgramNotFound)
}

// poolOf は、EPGStation の保存先ディレクトリに対応付けた Kotatsu のプール ID を返す。
// 空の名前は EPGStation の既定の保存先なので、Kotatsu の既定のプールを使うよう nil を返す。
func (a *applier) poolOf(directory string) (*string, bool) {
	if directory == "" {
		return nil, true
	}
	poolID, ok := a.opts.Pools[directory]
	if !ok {
		return nil, false
	}

	return &poolID, true
}

// rule は、EPGStation のルールから Kotatsu のルールを作る。
func (a *applier) rule(ctx context.Context, tx pgx.Tx, r *Rule) (uuid.UUID, error) {
	created, err := a.importer.rules.Create(ctx, tx, a.actor, a.ruleInput(r))
	if err != nil {
		return uuid.Nil(), err
	}

	return created.ID, nil
}

// ruleInput は、EPGStation のルールを Kotatsu のルールの内容に変換する。
// Kotatsu で表せない項目は、破棄したことをメモに残す。
func (a *applier) ruleInput(r *Rule) *rule.Input {
	conditions, notes := ruleConditions(r)

	var validFrom, validUntil *time.Time
	for _, period := range r.SearchPeriods {
		if validFrom == nil || period.StartAt.Before(*validFrom) {
			validFrom = new(period.StartAt.UTC())
		}
		if validUntil == nil || period.EndAt.After(*validUntil) {
			validUntil = new(period.EndAt.UTC())
		}
	}
	if len(r.SearchPeriods) > 1 {
		notes = append(notes, "複数の期間 (最初から最後までの 1 つの期間にまとめた)")
	}

	var window *int
	if r.AvoidDuplicate && r.PeriodToAvoidDuplicate != nil && *r.PeriodToAvoidDuplicate > 0 {
		window = new(min(*r.PeriodToAvoidDuplicate, maxDuplicateWindowDays))
	}

	overrides := new(domain.RecordingOverrides)
	poolID, ok := a.poolOf(r.ParentDirectoryName)
	if !ok {
		notes = append(notes, "保存先 "+r.ParentDirectoryName+" (プールを対応付けていない)")
	}
	overrides.PoolID = poolID
	notes = append(notes, droppedFields(r.TagIDs, r.Directory, r.RecordedFormat)...)

	return &rule.Input{
		Name:                ruleName(r),
		Memo:                memo("ルール", r.ID, notes),
		Enabled:             r.Enabled,
		Conditions:          conditions,
		Overrides:           overrides,
		ValidFrom:           validFrom,
		ValidUntil:          validUntil,
		AvoidDuplicates:     r.AvoidDuplicate,
		DuplicateWindowDays: window,
		FollowEventRelay:    false,
		// 「重複を避ける」を付けていたルールは、局をまたいだ同じエピソードも 1 本だけ録る (#1498)。
		BundleSameEpisodes: r.AvoidDuplicate,
		// EPGStation に前のエピソードを録らない設定はないので、切でインポートする (#1499)。
		SkipEarlierEpisodes: false,
		// インポートしたルールや見たいリストから作るルールは、どのグループにも入れない (#1493)。
		GroupID:   nil,
		KeepGroup: false,
	}
}

// ruleConditions は、EPGStation のルールの条件を、Kotatsu のルールの条件に変換する。表せない項目は、破棄したことを notes に返す。
func ruleConditions(r *Rule) (*match.Conditions, []string) {
	notes := []string{}
	exclude, ok := excludeKeywords(&r.IgnoreKeyword)
	if !ok {
		notes = append(notes, "除外キーワード "+truncate(r.IgnoreKeyword.Keyword, maxNotedKeywordLength)+" (すべての語を含む番組だけを除く条件にできない)")
	}
	conditions := &match.Conditions{
		Keywords:           keywords(&r.Keyword),
		KeywordMatch:       match.KeywordMatchAll,
		ExcludeKeywords:    exclude,
		ChannelTypes:       []string{},
		ServiceIDs:         []int64{},
		ExcludeServiceIDs:  []int64{},
		Genres:             []*match.Genre{},
		ExcludeGenres:      []*match.Genre{},
		TimeRanges:         []*match.TimeRange{},
		MinDurationSeconds: r.DurationMin,
		MaxDurationSeconds: r.DurationMax,
		FreeOnly:           r.FreeOnly,
		Marks:              []string{},
		ExcludeMarks:       []string{},
	}
	// EPGStation は、チャンネルを指定すると、放送波の種類を見ない。
	if len(r.ChannelIDs) > 0 {
		conditions.ServiceIDs = append(conditions.ServiceIDs, r.ChannelIDs...)
	} else {
		conditions.ChannelTypes = append(conditions.ChannelTypes, r.ChannelTypes...)
	}
	for _, genre := range r.Genres {
		conditions.Genres = append(conditions.Genres, &match.Genre{Lv1: genre.Genre, Lv2: genre.SubGenre})
	}
	for _, t := range r.Times {
		timeRanges, ok := timeRangesOf(t, r.IsTimeSpecification)
		if !ok {
			notes = append(notes, "曜日のない時刻の条件")

			continue
		}
		conditions.TimeRanges = append(conditions.TimeRanges, timeRanges...)
	}
	if r.IsTimeSpecification {
		notes = append(notes, "時刻指定 (番組の時刻の条件としてインポートした)")
	}

	return conditions, notes
}

// keywords は、EPGStation のキーワードを Kotatsu のキーワードに変換する。
// EPGStation は、正規表現でないキーワードを空白で区切り、すべてを含む番組を探すので、区切った語ごとのキーワードにする。
func keywords(option *KeywordOption) []*match.Keyword {
	result := []*match.Keyword{}
	if option.Keyword == "" {
		return result
	}
	fields := []match.Field{}
	if option.Name {
		fields = append(fields, match.FieldName)
	}
	if option.Description {
		fields = append(fields, match.FieldDescription)
	}
	if option.Extended {
		fields = append(fields, match.FieldExtended)
	}
	if len(fields) == 0 {
		fields = append(fields, match.FieldName)
	}
	texts := []string{option.Keyword}
	if !option.Regexp {
		texts = strings.Fields(option.Keyword)
	}
	for _, text := range texts {
		result = append(result, &match.Keyword{
			Text: text, Regexp: option.Regexp, CaseSensitive: option.CaseSensitive, Fields: slices.Clone(fields),
		})
	}

	return result
}

// excludeKeywords は、EPGStation の除外キーワードを Kotatsu の除外キーワードに変換する。
// EPGStation は空白で区切ったすべての語を 1 つの項目の中に含む番組だけを除く。Kotatsu はどれか 1 つの除外キーワードに一致した番組を除くので、
// 語ごとのキーワードに分けず、語をどの順に並べても一致する 1 つの正規表現にする。
// 語の端どうしが重なった番組名 (「ニュース スポーツ」に対する「ニュースポーツ」) には一致しないが、除かずに録画するだけなので許容する。
// 語が多いか長くて正規表現にできなければ、除外キーワードを破棄して false を返す。語の一部だけで除くと、録画するはずの番組を録り逃すためである。
func excludeKeywords(option *KeywordOption) ([]*match.Keyword, bool) {
	separated := keywords(option)
	if option.Regexp {
		return separated, true
	}
	words := distinctKeywords(separated)
	if len(words) <= 1 {
		return words, true
	}
	if len(words) > maxExcludeWords {
		return []*match.Keyword{}, false
	}

	// 照合では正規表現を正規化しないので、語を先に正規化する。
	quoted := make([]string, 0, len(words))
	for _, word := range words {
		quoted = append(quoted, regexp.QuoteMeta(domain.Normalize(word.Text)))
	}
	orders := []string{}
	for _, order := range permutations(quoted) {
		orders = append(orders, strings.Join(order, ".*"))
	}
	// 概要と詳細は改行を含むので、改行をはさんだ語にも一致させる。
	pattern := "(?s)" + strings.Join(orders, "|")
	if utf8.RuneCountInString(pattern) > maxKeywordLength {
		return []*match.Keyword{}, false
	}

	return []*match.Keyword{{Text: pattern, Regexp: true, CaseSensitive: option.CaseSensitive, Fields: words[0].Fields}}, true
}

// distinctKeywords は、同じ語と、ほかの語の一部になっている語を除いて返す。
// 「再 再放送」のような語では、「再放送」を含めば「再」も含む。
func distinctKeywords(words []*match.Keyword) []*match.Keyword {
	texts := make([]string, 0, len(words))
	for _, word := range words {
		text := domain.Normalize(word.Text)
		if !word.CaseSensitive {
			text = strings.ToLower(text)
		}
		texts = append(texts, text)
	}
	distinct := []*match.Keyword{}
	for i, word := range words {
		covered := false
		for j, text := range texts {
			// 同じ語は最初の 1 つを残す。
			if i != j && strings.Contains(text, texts[i]) && (text != texts[i] || j < i) {
				covered = true

				break
			}
		}
		if !covered {
			distinct = append(distinct, word)
		}
	}

	return distinct
}

// permutations は、words のすべての並べ方を返す。
func permutations(words []string) [][]string {
	if len(words) <= 1 {
		return [][]string{words}
	}
	result := [][]string{}
	for i, first := range words {
		for _, rest := range permutations(slices.Delete(slices.Clone(words), i, i+1)) {
			result = append(result, append([]string{first}, rest...))
		}
	}

	return result
}

// timeRangesOf は、EPGStation の時刻の条件を Kotatsu の時刻の範囲に変換する。曜日がなければ false を返す。
// 番組の照合では Start と Range が時、時刻指定のルールでは秒を表す。Start がなければ終日とする。
func timeRangesOf(t *SearchTime, timeSpecification bool) ([]*match.TimeRange, bool) {
	weekdays := []int{}
	for weekday := range 7 {
		if t.Week&(1<<weekday) != 0 {
			weekdays = append(weekdays, weekday)
		}
	}
	if len(weekdays) == 0 {
		return []*match.TimeRange{}, false
	}
	switch {
	case t.Start == nil || t.Range == nil:
		return []*match.TimeRange{{Weekdays: weekdays, StartMinute: 0, DurationMinutes: hoursPerDay * 60}}, true
	case timeSpecification:
		return []*match.TimeRange{{Weekdays: weekdays, StartMinute: *t.Start / 60, DurationMinutes: max(*t.Range/60, 1)}}, true
	default:
		return hourRangesOf(weekdays, *t.Start, *t.Range), true
	}
}

// hourRangesOf は、start 時から hours 時間の範囲を、Kotatsu の時刻の範囲に変換する。
// EPGStation は番組の始まる曜日と時を別々に確認するので、火曜日の 23 時から 3 時間の条件は、火曜日の 0 時台、1 時台、23 時台に一致する。
// Kotatsu の範囲は 0 時をまたぐと次の曜日へ続くので、0 時で 2 つに分け、どちらも同じ曜日にする。
// hours が 0 以下の範囲は、そのまま返して条件の検証で拒ませる。除くと、時刻で絞り込まないルールになる。
func hourRangesOf(weekdays []int, start, hours int) []*match.TimeRange {
	start %= hoursPerDay
	if hours >= hoursPerDay {
		start, hours = 0, hoursPerDay
	}
	afterMidnight := start + hours - hoursPerDay
	if afterMidnight <= 0 {
		return []*match.TimeRange{{Weekdays: weekdays, StartMinute: start * 60, DurationMinutes: hours * 60}}
	}

	return []*match.TimeRange{
		{Weekdays: weekdays, StartMinute: start * 60, DurationMinutes: (hoursPerDay - start) * 60},
		{Weekdays: slices.Clone(weekdays), StartMinute: 0, DurationMinutes: afterMidnight * 60},
	}
}

// ruleName は、ルールの名前を、キーワードから作る。キーワードがなければ、EPGStation のルールの ID を使う。
func ruleName(r *Rule) string {
	name := strings.TrimSpace(r.Keyword.Keyword)
	if name == "" {
		return "EPGStation #" + strconv.FormatInt(r.ID, 10)
	}

	return truncate(name, maxRuleNameLength)
}

// truncate は、text を先頭の limit 文字までにする。
func truncate(text string, limit int) string {
	if utf8.RuneCountInString(text) <= limit {
		return text
	}

	return string([]rune(text)[:limit])
}

// droppedFields は、Kotatsu にインポートしない録画の設定のうち、値が入っているものの説明を返す。
// 末尾の欠けの許容 (allowEndLack) は、EPGStation の既定で有効なので、メモに残すと、ほとんどのルールに同じ注記が付く。そのため残さない。
func droppedFields(tagIDs []int64, directory, recordedFormat string) []string {
	notes := []string{}
	if len(tagIDs) > 0 {
		notes = append(notes, "録画に付けるタグ")
	}
	if directory != "" {
		notes = append(notes, "保存先のサブディレクトリ "+directory)
	}
	if recordedFormat != "" {
		notes = append(notes, "ファイル名の形式 "+recordedFormat)
	}

	return notes
}

// memo は、インポート元と、インポートできなかった項目をメモにする。
func memo(kind string, sourceID int64, notes []string) string {
	text := fmt.Sprintf("EPGStation の%s #%d からインポートしました。", kind, sourceID)
	if len(notes) > 0 {
		text += "\nインポートできなかった項目: " + strings.Join(notes, "、")
	}

	return text
}

// reserve は、EPGStation の手動予約から Kotatsu の予約を作る。開始済みの予約はインポートしない。
func (a *applier) reserve(ctx context.Context, tx pgx.Tx, r *Reserve) (uuid.UUID, error) {
	if !r.StartAt.After(a.importer.clock.Now()) {
		return uuid.Nil(), skip("the reservation has already started")
	}
	if !a.services[r.ChannelID] {
		return uuid.Nil(), skip("service %d is not in Kotatsu", r.ChannelID)
	}
	poolID, ok := a.poolOf(r.ParentDirectoryName)
	if !ok {
		return uuid.Nil(), skip("directory %q is not mapped to a pool", r.ParentDirectoryName)
	}
	overrides := &domain.RecordingOverrides{PoolID: poolID, FileNameTemplate: nil, StartMarginSeconds: nil, EndMarginSeconds: nil, Priority: nil, JoinSegments: nil, DetectCM: nil, GenerateCaptions: nil, TranscodePreset: nil, TranscodeFrameRate: nil, CMDetector: nil}

	created, err := a.createReservation(ctx, tx, r, overrides)
	if err != nil {
		return uuid.Nil(), err
	}
	if r.IsSkip {
		if _, err := a.importer.reservations.Update(ctx, tx, a.actor, created.ID, &reserve.Update{
			Enabled: new(false), FollowEventRelay: nil, Overrides: nil, StartAt: nil, EndAt: nil, Name: nil,
		}); err != nil {
			return uuid.Nil(), err
		}
	}

	return created.ID, nil
}

// createReservation は、時刻予約か番組予約を作る。番組予約の番組がすでに予約されていれば、インポートしない。
func (a *applier) createReservation(ctx context.Context, tx pgx.Tx, r *Reserve, overrides *domain.RecordingOverrides) (*domain.Reservation, error) {
	if r.IsTimeSpecified {
		return a.importer.reservations.CreateTime(ctx, tx, a.actor, &reserve.TimeInput{
			ServiceID: r.ChannelID, StartAt: r.StartAt.UTC(), EndAt: r.EndAt.UTC(), Name: r.Name, Overrides: overrides,
		})
	}
	if r.ProgramID == nil {
		return nil, skip("the program reservation has no program")
	}
	reservation, created, err := a.importer.reservations.CreateProgram(ctx, tx, a.actor, &reserve.ProgramInput{
		ServiceID: *r.ProgramID / mirakurunIDBase, EventID: *r.ProgramID % mirakurunIDBase,
		FollowEventRelay: r.IsEventRelay, Overrides: overrides, EnableExisting: false,
	})
	if err != nil {
		return nil, err
	}
	if !created {
		return nil, skip("the program is already reserved")
	}

	return reservation, nil
}

// recordingAndPublish は、録画をインポートし、録画の変更を通知する (#868)。
func (a *applier) recordingAndPublish(ctx context.Context, tx pgx.Tx, r *Recording) (uuid.UUID, error) {
	recordingID, err := a.recording(ctx, tx, r)
	if err != nil || recordingID == uuid.Nil() {
		return recordingID, err
	}
	if _, err := notify.Publish(ctx, tx, a.importer.clock, notify.RecordingsChannel); err != nil {
		return uuid.Nil(), err
	}

	return recordingID, nil
}

// recording は、EPGStation の録画済みの番組と、そのファイルを Kotatsu の録画として記録する。
// 録画中の番組と、プールを対応付けたディレクトリにファイルがない録画はインポートしない。
func (a *applier) recording(ctx context.Context, tx pgx.Tx, r *Recording) (uuid.UUID, error) {
	if r.IsRecording {
		return uuid.Nil(), skip("the program is still being recorded")
	}
	if !a.services[r.ChannelID] {
		return uuid.Nil(), skip("service %d is not in Kotatsu", r.ChannelID)
	}
	type mappedFile struct {
		poolID string
		file   *VideoFile
	}
	files := []*mappedFile{}
	for _, file := range r.Files {
		if poolID, ok := a.opts.Pools[file.ParentDirectoryName]; ok {
			files = append(files, &mappedFile{poolID: poolID, file: file})
		}
	}
	if len(files) == 0 {
		return uuid.Nil(), skip("no file is in a directory mapped to a pool")
	}

	q := sqlc.New(tx)
	now := a.importer.clock.Now()
	startAt, endAt := r.StartAt.UTC(), r.EndAt.UTC()
	var eventID *int64
	if r.ProgramID != nil {
		eventID = new(*r.ProgramID % mirakurunIDBase)
	}
	drop, state := dropAndState(r.Drop)
	extended, genres, err := encodeProgramInfo(r)
	if err != nil {
		return uuid.Nil(), err
	}
	recordingID := id.New()
	err = q.InsertImportedRecording(ctx, sqlc.InsertImportedRecordingParams{
		ID: recordingID, ServiceID: r.ChannelID, EventID: eventID, Name: r.Name, Description: r.Description,
		Extended: extended, Genres: genres,
		NameNormalized: new(domain.Normalize(r.Name)), Series: episode.SeriesOf(r.Name), DescriptionNormalized: new(domain.Normalize(r.Description)),
		StartAt: startAt, EndAt: endAt, State: state, Protected: r.IsProtected,
		Drops: drop.DropCount, Errors: drop.ErrorCount, Scrambled: drop.ScramblingCount, Now: now,
	})
	if err != nil {
		return uuid.Nil(), fmt.Errorf("failed to insert the recording: %w", err)
	}
	for _, f := range files {
		kind := "other"
		if f.file.Type == VideoFileTypeTS {
			kind = "segment"
		}
		err := q.InsertImportedRecordingFile(ctx, sqlc.InsertImportedRecordingFileParams{
			ID: id.New(), RecordingID: recordingID, Kind: kind, PoolID: f.poolID, Path: f.file.FilePath, Size: f.file.Size,
			StartedAt: startAt, EndedAt: &endAt, Now: now,
		})
		if err != nil {
			return uuid.Nil(), fmt.Errorf("failed to insert the file %s/%s: %w", f.poolID, f.file.FilePath, err)
		}
	}
	for _, tagID := range r.TagIDs {
		name, ok := a.tags[tagID]
		if !ok || strings.TrimSpace(name) == "" {
			continue
		}
		kotatsuTagID, err := q.UpsertTag(ctx, sqlc.UpsertTagParams{ID: id.New(), Name: strings.TrimSpace(name), Now: now})
		if err != nil {
			return uuid.Nil(), fmt.Errorf("failed to create the tag %q: %w", name, err)
		}
		if err := q.InsertRecordingTag(ctx, sqlc.InsertRecordingTagParams{RecordingID: recordingID, TagID: kotatsuTagID}); err != nil {
			return uuid.Nil(), fmt.Errorf("failed to tag the recording: %w", err)
		}
	}

	// TS のセグメントがあれば、nekonote がインデックスとドロップの集計を作り、続けて画像を作る (設計書 6.3)。
	// エンコード済みのファイルしかない録画には、作るものがない。
	if slices.ContainsFunc(files, func(f *mappedFile) bool { return f.file.Type == VideoFileTypeTS }) {
		params := []river.InsertManyParams{{Args: analysis.AnalyzeArgs{RecordingID: recordingID}, InsertOpts: nil}}
		if _, err := a.importer.inserter.InsertManyTx(ctx, tx, params); err != nil {
			return uuid.Nil(), fmt.Errorf("failed to enqueue the analysis: %w", err)
		}
	}

	return recordingID, nil
}

// dropAndState は、ドロップの集計と、録画の状態を返す。集計がなければ、どれも 0 にする。
// Kotatsu の録画と同じく、ドロップがあれば、録画の状態をドロップありにする。
func dropAndState(drop *DropLog) (*DropLog, domain.RecordingState) {
	if drop == nil {
		drop = &DropLog{ErrorCount: 0, DropCount: 0, ScramblingCount: 0}
	}
	// 途切れた区間は、インポートした後に解析して求める。
	return drop, domain.FinishedRecordingState(false, drop.DropCount)
}

// encodeProgramInfo は、録画の詳細とジャンルを、Kotatsu の録画の extended と genres の JSON にする。
// ジャンルは番組表と同じ形 (lv1、lv2、un1、un2) にする。EPGStation は拡張のジャンル (大分類が 0xE 以上) を残さないので、
// un1 と un2 は 0 にする。小分類がなければ、Mirakurun が lv2 を返さなかった番組と同じく 0 にする。
func encodeProgramInfo(r *Recording) ([]byte, []byte, error) {
	extended := r.Extended
	if extended == nil {
		extended = map[string]string{}
	}
	encodedExtended, err := json.Marshal(extended)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to encode the extended description: %w", err)
	}
	genres := make([]*domain.Genre, 0, len(r.Genres))
	for _, g := range r.Genres {
		genre := &domain.Genre{Lv1: g.Genre, Lv2: 0, Un1: 0, Un2: 0}
		if g.SubGenre != nil {
			genre.Lv2 = *g.SubGenre
		}
		genres = append(genres, genre)
	}
	encodedGenres, err := json.Marshal(genres)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to encode the genres: %w", err)
	}

	return encodedExtended, encodedGenres, nil
}

// history は、EPGStation の録画履歴を、Kotatsu の重複の回避に使う録画履歴として記録する。
// EPGStation の録画履歴には終わりの時刻しかないので、始まりも終わりの時刻にする。
func (a *applier) history(ctx context.Context, tx pgx.Tx, h *RecordedHistory) (uuid.UUID, error) {
	if !a.services[h.ChannelID] {
		return uuid.Nil(), skip("service %d is not in Kotatsu", h.ChannelID)
	}
	historyID := id.New()
	endAt := h.EndAt.UTC()
	err := sqlc.New(tx).InsertRecordingHistory(ctx, sqlc.InsertRecordingHistoryParams{
		ID: historyID, ServiceID: h.ChannelID, TitleKey: rule.TitleKey(h.Name), Name: h.Name, Series: episode.SeriesOf(h.Name),
		StartAt: endAt, EndAt: endAt, Now: a.importer.clock.Now(),
	})
	if err != nil {
		return uuid.Nil(), fmt.Errorf("failed to insert the recording history: %w", err)
	}

	return historyID, nil
}

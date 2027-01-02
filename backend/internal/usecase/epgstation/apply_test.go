package epgstation_test

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/domain/episode"
	"github.com/SlashNephy/kotatsu/internal/domain/match"
	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/jobs"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/query"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/epgstation"
	"github.com/SlashNephy/kotatsu/internal/usecase/reserve"
	"github.com/SlashNephy/kotatsu/internal/usecase/rule"
)

const (
	// missingServiceID は、Kotatsu にないサービスの ID。
	missingServiceID = 3273601025
	// eventID は、EPG にある番組 programID の eventId。EPGStation の番組の ID は、チャンネルの ID × 100000 + eventId になる。
	eventID = programID % 100000
	// encodedPool は、エンコード済みのファイルのディレクトリに対応付けるプール ID。
	encodedPool = "encoded"

	programName = "こたつ特集"
	kotatsu     = "こたつ"
	mikan       = "みかん"
	// contentHeading と content、castHeading と cast は、番組の詳細の見出しと本文。
	contentHeading = "番組内容"
	content        = "詳細"
	castHeading    = "出演者"
	cast           = kotatsu + "\n" + mikan
	regexpKeyword  = "^こたつ (特集|入門)"
	encodedFile    = "こたつ特集.mp4"
	cleanFile      = "clean.m2ts"
	// segmentKind は、TS のセグメントを表す録画ファイルの種類。
	segmentKind = "segment"
)

type applyFixture struct {
	pool     *pgxpool.Pool
	clock    *clocktest.Fake
	userID   uuid.UUID
	importer *epgstation.Importer
}

func newApplyFixture(t *testing.T) *applyFixture {
	t.Helper()

	pool, err := database.Open(t.Context(), databasetest.NewMigrated(t))
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	clk := clocktest.NewFake(time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC))
	_, err = pool.Exec(t.Context(), "INSERT INTO channel_types (type, display_name, sort_order) VALUES ('GR', '地上波', 10)")
	require.NoError(t, err)
	_, err = pool.Exec(t.Context(), `INSERT INTO services (id, network_id, sid, name, name_normalized, service_type, channel_type, channel, created_at, updated_at)
		VALUES ($1, 32736, 1024, 'こたつテスト1', 'こたつテスト1', 1, 'GR', '27', $2, $2)`, channelID, clk.Now())
	require.NoError(t, err)
	_, err = pool.Exec(t.Context(), `INSERT INTO programs (service_id, event_id, mirakurun_id, start_at, end_at, end_undecided, is_free,
		name, description, name_normalized, description_normalized, extended, genres, related_items, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, false, true, 'こたつ特集', '', 'こたつ特集', '', '{}', '[]', '[]', $6, $6)`,
		channelID, eventID, int64(programID), clk.Now().Add(2*time.Hour), clk.Now().Add(150*time.Minute), clk.Now())
	require.NoError(t, err)
	userID := id.New()
	require.NoError(t, sqlc.New(pool).InsertUser(t.Context(), sqlc.InsertUserParams{
		ID: userID, Username: "mikan", DisplayName: mikan, Role: "admin", PasswordHash: nil, CreatedAt: clk.Now(),
	}))

	inserter, err := jobs.NewClient(pool, slog.New(slog.DiscardHandler), &jobs.Options{PollOnly: false, Workers: nil, PeriodicJobs: nil})
	require.NoError(t, err)

	return &applyFixture{pool: pool, clock: clk, userID: userID, importer: epgstation.NewImporter(clk, audit.NewRecorder(clk), inserter)}
}

func (f *applyFixture) apply(t *testing.T, snapshot *epgstation.Snapshot) *epgstation.Result {
	t.Helper()

	return f.applyFrom(t, "", snapshot)
}

// applyFrom は、instance と名付けた EPGStation からインポートする。
func (f *applyFixture) applyFrom(t *testing.T, instance string, snapshot *epgstation.Snapshot) *epgstation.Result {
	t.Helper()

	result, err := f.importer.Apply(t.Context(), f.pool, snapshot, &epgstation.ApplyOptions{
		Pools:  map[string]string{recordedDirectory: mainPool, encodedDirectory: encodedPool},
		UserID: f.userID, Instance: instance,
	})
	require.NoError(t, err)

	return result
}

// targetOf は、インポートしたデータから作った行の ID を返す。
func (f *applyFixture) targetOf(t *testing.T, kind epgstation.Kind, sourceID int64) uuid.UUID {
	t.Helper()

	targetID, err := sqlc.New(f.pool).GetImportedTarget(t.Context(), sqlc.GetImportedTargetParams{Source: "epgstation", Kind: string(kind), SourceID: sourceID})
	require.NoError(t, err)

	return targetID
}

func emptySnapshot() *epgstation.Snapshot {
	return &epgstation.Snapshot{
		Rules:          []*epgstation.Rule{},
		ManualReserves: []*epgstation.Reserve{},
		Recordings:     []*epgstation.Recording{},
		Histories:      []*epgstation.RecordedHistory{},
		Tags:           []*epgstation.Tag{},
	}
}

// importedRule は、インポートしたルールのうち、EPGStation のルールから決まる項目。
type importedRule struct {
	Name                string
	Memo                string
	Enabled             bool
	Conditions          *match.Conditions
	Overrides           *domain.RecordingOverrides
	ValidFrom           *time.Time
	ValidUntil          *time.Time
	AvoidDuplicates     bool
	DuplicateWindowDays *int
	BundleSameEpisodes  bool
}

// baseRule は、チャンネル種別の地上波のほかは、どの項目も空の EPGStation のルール。
// 番組を選ぶ条件がないルールはインポートしない (#1501) ので、チャンネル種別だけを入れておく。
func baseRule() *epgstation.Rule {
	return &epgstation.Rule{
		ID: 1, Enabled: true,
		Keyword:       epgstation.KeywordOption{Keyword: "", CaseSensitive: false, Regexp: false, Name: true, Description: false, Extended: false},
		IgnoreKeyword: epgstation.KeywordOption{Keyword: "", CaseSensitive: false, Regexp: false, Name: false, Description: false, Extended: false},
		ChannelTypes:  []string{"GR"}, ChannelIDs: []int64{}, Genres: []*epgstation.Genre{}, Times: []*epgstation.SearchTime{},
		SearchPeriods: []*epgstation.Period{}, TagIDs: []int64{},
	}
}

// baseConditions は、baseRule をインポートしたときの条件。
func baseConditions() *match.Conditions {
	return &match.Conditions{
		Keywords: []*match.Keyword{}, KeywordMatch: match.KeywordMatchAll, ExcludeKeywords: []*match.Keyword{}, ChannelTypes: []string{"GR"}, ServiceIDs: []int64{},
		Genres: []*match.Genre{}, ExcludeGenres: []*match.Genre{}, TimeRanges: []*match.TimeRange{},
		MinDurationSeconds: nil, MaxDurationSeconds: nil, FreeOnly: false,
	}
}

func noOverrides() *domain.RecordingOverrides {
	return &domain.RecordingOverrides{PoolID: nil, FileNameTemplate: nil, StartMarginSeconds: nil, EndMarginSeconds: nil, Priority: nil}
}

// TestApplyRules は、EPGStation のルールの各項目を、Kotatsu のルールの対応する項目に変換することを確認する。
func TestApplyRules(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name   string
		modify func(r *epgstation.Rule)
		want   func(r *importedRule)
	}{
		{
			name: "キーワードは空白で区切ってすべてを含む条件にし、除外キーワードはすべての語を含む番組を除く 1 つの正規表現にする",
			modify: func(r *epgstation.Rule) {
				r.Keyword = epgstation.KeywordOption{Keyword: "こたつ　みかん", CaseSensitive: true, Regexp: false, Name: true, Description: true, Extended: false}
				r.IgnoreKeyword = epgstation.KeywordOption{Keyword: "再放送 [二]", CaseSensitive: false, Regexp: false, Name: false, Description: false, Extended: true}
			},
			want: func(r *importedRule) {
				r.Name = "こたつ　みかん"
				fields := []match.Field{match.FieldName, match.FieldDescription}
				r.Conditions.Keywords = []*match.Keyword{
					{Text: kotatsu, Regexp: false, CaseSensitive: true, Fields: fields},
					{Text: mikan, Regexp: false, CaseSensitive: true, Fields: fields},
				}
				r.Conditions.ExcludeKeywords = []*match.Keyword{
					{Text: `(?s)再放送.*\[二\]|\[二\].*再放送`, Regexp: true, CaseSensitive: false, Fields: []match.Field{match.FieldExtended}},
				}
			},
		},
		{
			name: "語の多い除外キーワードは、破棄してメモに残す",
			modify: func(r *epgstation.Rule) {
				r.IgnoreKeyword = epgstation.KeywordOption{Keyword: "再放送 傑作選 総集編 予告", CaseSensitive: false, Regexp: false, Name: true, Description: false, Extended: false}
			},
			want: func(r *importedRule) {
				r.Memo = "EPGStation のルール #1 からインポートしました。\nインポートできなかった項目: " +
					"除外キーワード 再放送 傑作選 総集編 予告 (すべての語を含む番組だけを除く条件にできない)"
			},
		},
		{
			name: "正規表現がキーワードの長さの上限を超える除外キーワードは、破棄して先頭だけをメモに残す",
			modify: func(r *epgstation.Rule) {
				r.IgnoreKeyword = epgstation.KeywordOption{
					Keyword: strings.Repeat("あ", 900) + " " + strings.Repeat("い", 900), CaseSensitive: false, Regexp: false, Name: true, Description: false, Extended: false,
				}
			},
			want: func(r *importedRule) {
				r.Memo = "EPGStation のルール #1 からインポートしました。\nインポートできなかった項目: " +
					"除外キーワード " + strings.Repeat("あ", 200) + " (すべての語を含む番組だけを除く条件にできない)"
			},
		},
		{
			name: "正規表現は区切らず、照合する項目がなければ番組名と照合する",
			modify: func(r *epgstation.Rule) {
				r.Keyword = epgstation.KeywordOption{Keyword: regexpKeyword, CaseSensitive: false, Regexp: true, Name: false, Description: false, Extended: false}
			},
			want: func(r *importedRule) {
				r.Name = regexpKeyword
				r.Conditions.Keywords = []*match.Keyword{
					{Text: regexpKeyword, Regexp: true, CaseSensitive: false, Fields: []match.Field{match.FieldName}},
				}
			},
		},
		{
			name: "チャンネルを指定していれば、放送波の種類より優先する",
			modify: func(r *epgstation.Rule) {
				r.ChannelTypes = []string{"GR", "BS"}
				r.ChannelIDs = []int64{channelID}
			},
			want: func(r *importedRule) {
				r.Conditions.ChannelTypes, r.Conditions.ServiceIDs = []string{}, []int64{channelID}
			},
		},
		{
			name: "放送波の種類、ジャンル、長さ、無料放送を写す",
			modify: func(r *epgstation.Rule) {
				r.ChannelTypes = []string{"GR", "BS"}
				r.Genres = []*epgstation.Genre{{Genre: 7, SubGenre: nil}, {Genre: 0, SubGenre: new(1)}}
				r.DurationMin, r.DurationMax = new(600), new(3600)
				r.FreeOnly = true
			},
			want: func(r *importedRule) {
				r.Conditions.ChannelTypes = []string{"GR", "BS"}
				r.Conditions.Genres = []*match.Genre{{Lv1: 7, Lv2: nil}, {Lv1: 0, Lv2: new(1)}}
				r.Conditions.MinDurationSeconds, r.Conditions.MaxDurationSeconds = new(600), new(3600)
				r.Conditions.FreeOnly = true
			},
		},
		{
			name: "時刻は時を分にし、曜日のビットを曜日の番号にする",
			modify: func(r *epgstation.Rule) {
				r.Times = []*epgstation.SearchTime{
					{Start: new(20), Range: new(3), Week: 0x3E},
					{Start: nil, Range: nil, Week: 0x41},
					{Start: new(1), Range: new(1), Week: 0},
				}
			},
			want: func(r *importedRule) {
				r.Conditions.TimeRanges = []*match.TimeRange{
					{Weekdays: []int{1, 2, 3, 4, 5}, StartMinute: 1200, DurationMinutes: 180},
					{Weekdays: []int{0, 6}, StartMinute: 0, DurationMinutes: 1440},
				}
				r.Memo = "EPGStation のルール #1 からインポートしました。\nインポートできなかった項目: 曜日のない時刻の条件"
			},
		},
		{
			name: "時刻指定のルールは、秒を分にして番組の時刻の条件にする",
			modify: func(r *epgstation.Rule) {
				r.IsTimeSpecification = true
				r.Times = []*epgstation.SearchTime{{Start: new(21*3600 + 1800), Range: new(1800), Week: 0x01}}
			},
			want: func(r *importedRule) {
				r.Conditions.TimeRanges = []*match.TimeRange{{Weekdays: []int{0}, StartMinute: 1290, DurationMinutes: 30}}
				r.Memo = "EPGStation のルール #1 からインポートしました。\nインポートできなかった項目: 時刻指定 (番組の時刻の条件としてインポートした)"
			},
		},
		{
			name: "複数の期間は、最初から最後までの 1 つの期間にまとめる",
			modify: func(r *epgstation.Rule) {
				r.SearchPeriods = []*epgstation.Period{
					{StartAt: start.AddDate(0, 1, 0), EndAt: start.AddDate(0, 2, 0)},
					{StartAt: start, EndAt: start.AddDate(0, 0, 7)},
				}
			},
			want: func(r *importedRule) {
				r.ValidFrom, r.ValidUntil = new(start), new(start.AddDate(0, 2, 0))
				r.Memo = "EPGStation のルール #1 からインポートしました。\nインポートできなかった項目: 複数の期間 (最初から最後までの 1 つの期間にまとめた)"
			},
		},
		{
			name: "重複を避けないルールには、重複を避ける期間を付けない",
			modify: func(r *epgstation.Rule) {
				r.AvoidDuplicate = false
				r.PeriodToAvoidDuplicate = new(30)
			},
			want: func(*importedRule) {},
		},
		{
			name: "重複の回避と、その期間を写す",
			modify: func(r *epgstation.Rule) {
				r.AvoidDuplicate = true
				r.PeriodToAvoidDuplicate = new(30)
			},
			want: func(r *importedRule) {
				r.AvoidDuplicates = true
				r.DuplicateWindowDays = new(30)
				r.BundleSameEpisodes = true
			},
		},
		{
			name: "重複を避ける期間が 0 日なら、期間を区切らない",
			modify: func(r *epgstation.Rule) {
				r.AvoidDuplicate = true
				r.PeriodToAvoidDuplicate = new(0)
			},
			want: func(r *importedRule) {
				r.AvoidDuplicates = true
				r.BundleSameEpisodes = true
			},
		},
		{
			name: "保存先のディレクトリは、対応付けたプールにする",
			modify: func(r *epgstation.Rule) {
				r.Enabled = false
				r.ParentDirectoryName = recordedDirectory
			},
			want: func(r *importedRule) {
				r.Enabled = false
				r.Overrides.PoolID = new(mainPool)
			},
		},
		{
			name: "対応付けていない保存先と、インポートしない録画の設定は、末尾の欠けの許容を除いてメモに残す",
			modify: func(r *epgstation.Rule) {
				r.ParentDirectoryName = animeDirectory
				r.TagIDs = []int64{1}
				r.Directory = kotatsu
				r.RecordedFormat = recordedFormat
				r.AllowEndLack = true
			},
			want: func(r *importedRule) {
				r.Memo = "EPGStation のルール #1 からインポートしました。\nインポートできなかった項目: 保存先 anime (プールを対応付けていない)、" +
					"録画に付けるタグ、保存先のサブディレクトリ こたつ、ファイル名の形式 %TITLE%"
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newApplyFixture(t)
			source := baseRule()
			tt.modify(source)
			snapshot := emptySnapshot()
			snapshot.Rules = []*epgstation.Rule{source}

			result := f.apply(t, snapshot)
			assert.Equal(t, map[epgstation.Kind]int{epgstation.KindRule: 1}, result.Imported)
			assert.Empty(t, result.Skipped)

			created, err := rule.NewRules(f.clock, audit.NewRecorder(f.clock)).Get(t.Context(), f.pool, f.targetOf(t, epgstation.KindRule, 1))
			require.NoError(t, err)
			want := &importedRule{
				Name: "EPGStation #1", Memo: "EPGStation のルール #1 からインポートしました。", Enabled: true,
				Conditions: baseConditions(), Overrides: noOverrides(),
				ValidFrom: nil, ValidUntil: nil, AvoidDuplicates: false, DuplicateWindowDays: nil,
			}
			tt.want(want)
			assert.Equal(t, want, &importedRule{
				Name: created.Name, Memo: created.Memo, Enabled: created.Enabled, Conditions: created.Conditions, Overrides: created.Overrides,
				ValidFrom: created.ValidFrom, ValidUntil: created.ValidUntil,
				AvoidDuplicates: created.AvoidDuplicates, DuplicateWindowDays: created.DuplicateWindowDays,
				BundleSameEpisodes: created.BundleSameEpisodes,
			})
			assert.Equal(t, &f.userID, created.CreatedBy)
		})
	}
}

// TestApplyRuleSkipsInvalidRule は、Kotatsu で使えない正規表現のルールを飛ばし、残りのルールをインポートすることを確認する。
func TestApplyRuleSkipsInvalidRule(t *testing.T) {
	t.Parallel()

	f := newApplyFixture(t)
	invalid := baseRule()
	// RE2 は先読みを扱えない。
	invalid.Keyword = epgstation.KeywordOption{Keyword: "こたつ(?!特集)", CaseSensitive: false, Regexp: true, Name: true, Description: false, Extended: false}
	valid := baseRule()
	valid.ID = 2
	snapshot := emptySnapshot()
	snapshot.Rules = []*epgstation.Rule{invalid, valid}

	result := f.apply(t, snapshot)
	assert.Equal(t, map[epgstation.Kind]int{epgstation.KindRule: 1}, result.Imported)
	require.Len(t, result.Skipped, 1)
	assert.Equal(t, epgstation.KindRule, result.Skipped[0].Kind)
	assert.Equal(t, int64(1), result.Skipped[0].SourceID)
	assert.Contains(t, result.Skipped[0].Reason, "invalid regular expression")
	var rules int
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT count(*) FROM rules").Scan(&rules))
	assert.Equal(t, 1, rules)
}

// TestApplyRuleSkipsUnconditionedRule は、時間帯と曜日だけのルールを、インポートせずに理由を残すことを確認する (#1501)。
// インポートすると、その時間の全局を録ってディスクを埋める。チャンネル種別だけのルールはインポートする。
func TestApplyRuleSkipsUnconditionedRule(t *testing.T) {
	t.Parallel()

	f := newApplyFixture(t)
	timeOnly := baseRule()
	timeOnly.ChannelTypes = []string{}
	timeOnly.Times = []*epgstation.SearchTime{{Start: new(19), Range: new(1), Week: 0b0111110}}
	typeOnly := baseRule()
	typeOnly.ID = 2
	snapshot := emptySnapshot()
	snapshot.Rules = []*epgstation.Rule{timeOnly, typeOnly}

	plan := epgstation.NewPlan(snapshot, &epgstation.PlanOptions{Now: time.Now(), Pools: map[string]string{}})
	assert.Equal(t, 1, plan.Rules)
	assert.Equal(t, 1, plan.UnconditionedRules)

	result := f.apply(t, snapshot)
	assert.Equal(t, map[epgstation.Kind]int{epgstation.KindRule: 1}, result.Imported)
	require.Len(t, result.Skipped, 1)
	assert.Equal(t, int64(1), result.Skipped[0].SourceID)
	assert.Contains(t, result.Skipped[0].Reason, "conditions must include a keyword")
}

// TestApplyRuleIsMatched は、インポートしたルールが、Kotatsu のルールの照合で番組に一致し、ルール予約を作ることを確認する。
func TestApplyRuleIsMatched(t *testing.T) {
	t.Parallel()

	f := newApplyFixture(t)
	source := baseRule()
	source.Keyword = epgstation.KeywordOption{Keyword: "こたつ 特集", CaseSensitive: false, Regexp: false, Name: true, Description: false, Extended: false}
	source.ChannelTypes = []string{"GR"}
	snapshot := emptySnapshot()
	snapshot.Rules = []*epgstation.Rule{source}
	f.apply(t, snapshot)

	location, err := time.LoadLocation("Asia/Tokyo")
	require.NoError(t, err)
	reservations := reserve.NewReservations(f.clock, audit.NewRecorder(f.clock))
	engine := rule.NewEngine(f.pool, f.clock, location, func(context.Context, pgx.Tx) error { return nil }, reservations)
	result, err := engine.Run(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 1, result.Created)

	var kind string
	var gotEventID int64
	var ruleID uuid.UUID
	require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT r.kind, r.event_id, rr.rule_id FROM reservations r
		JOIN reservation_rules rr ON rr.reservation_id = r.id`).Scan(&kind, &gotEventID, &ruleID))
	assert.Equal(t, string(domain.ReservationKindRule), kind)
	assert.Equal(t, int64(eventID), gotEventID)
	assert.Equal(t, f.targetOf(t, epgstation.KindRule, 1), ruleID)
}

// importedReservation は、インポートした予約のうち、EPGStation の予約から決まる項目。
type importedReservation struct {
	Kind             domain.ReservationKind
	ServiceID        int64
	EventID          *int64
	StartAt          time.Time
	Name             string
	Enabled          bool
	FollowEventRelay bool
	Overrides        *domain.RecordingOverrides
}

// TestApplyReserves は、手動予約を番組予約か時刻予約としてインポートし、インポートできないものを理由と一緒に飛ばすことを確認する。
func TestApplyReserves(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC)
	reserveAt := func(id int64, startAt time.Time) *epgstation.Reserve {
		return &epgstation.Reserve{
			ID: id, ChannelID: channelID, ChannelType: "GR", StartAt: startAt, EndAt: startAt.Add(30 * time.Minute),
			Name: programName, TagIDs: []int64{},
		}
	}
	tests := []struct {
		name       string
		reserve    func() *epgstation.Reserve
		want       *importedReservation
		wantReason string
	}{
		{
			name: "時刻予約",
			reserve: func() *epgstation.Reserve {
				r := reserveAt(1, now.Add(time.Hour))
				r.IsTimeSpecified = true
				r.ParentDirectoryName = recordedDirectory

				return r
			},
			want: &importedReservation{
				Kind: domain.ReservationKindTime, ServiceID: channelID, EventID: nil, StartAt: now.Add(time.Hour), Name: programName,
				Enabled: true, FollowEventRelay: false,
				Overrides: &domain.RecordingOverrides{PoolID: new(mainPool), FileNameTemplate: nil, StartMarginSeconds: nil, EndMarginSeconds: nil, Priority: nil},
			},
		},
		{
			name: "番組予約は、番組情報を EPG から写し、スキップは無効にする",
			reserve: func() *epgstation.Reserve {
				r := reserveAt(1, now.Add(2*time.Hour))
				r.ProgramID = new(int64(programID))
				r.IsSkip = true
				r.IsEventRelay = true

				return r
			},
			want: &importedReservation{
				Kind: domain.ReservationKindProgram, ServiceID: channelID, EventID: new(int64(eventID)), StartAt: now.Add(2 * time.Hour), Name: programName,
				Enabled: false, FollowEventRelay: true, Overrides: noOverrides(),
			},
		},
		{
			name: "EPG にない番組は飛ばす",
			reserve: func() *epgstation.Reserve {
				r := reserveAt(1, now.Add(2*time.Hour))
				r.ProgramID = new(int64(programID + 1))

				return r
			},
			wantReason: "program not found: service 3273601024, event 12346",
		},
		{
			name:       "開始済みの予約は飛ばす",
			reserve:    func() *epgstation.Reserve { return reserveAt(1, now) },
			wantReason: "the reservation has already started",
		},
		{
			name: "Kotatsu にないサービスの予約は飛ばす",
			reserve: func() *epgstation.Reserve {
				r := reserveAt(1, now.Add(time.Hour))
				r.ChannelID = missingServiceID

				return r
			},
			wantReason: "service 3273601025 is not in Kotatsu",
		},
		{
			name: "プールを対応付けていない保存先の予約は飛ばす",
			reserve: func() *epgstation.Reserve {
				r := reserveAt(1, now.Add(time.Hour))
				r.IsTimeSpecified = true
				r.ParentDirectoryName = animeDirectory

				return r
			},
			wantReason: `directory "anime" is not mapped to a pool`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newApplyFixture(t)
			snapshot := emptySnapshot()
			snapshot.ManualReserves = []*epgstation.Reserve{tt.reserve()}

			result := f.apply(t, snapshot)
			if tt.wantReason != "" {
				assert.Empty(t, result.Imported)
				assert.Equal(t, []*epgstation.Skipped{{Kind: epgstation.KindReserve, SourceID: 1, Reason: tt.wantReason}}, result.Skipped)
				var reservations int
				require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT count(*) FROM reservations").Scan(&reservations))
				assert.Zero(t, reservations)

				return
			}
			assert.Equal(t, map[epgstation.Kind]int{epgstation.KindReserve: 1}, result.Imported)
			created, err := query.New(f.pool).GetReservation(t.Context(), f.targetOf(t, epgstation.KindReserve, 1))
			require.NoError(t, err)
			assert.Equal(t, tt.want, &importedReservation{
				Kind: created.Kind, ServiceID: created.ServiceID, EventID: created.EventID, StartAt: created.StartAt, Name: created.Name,
				Enabled: created.Enabled, FollowEventRelay: created.FollowEventRelay, Overrides: created.Overrides,
			})
		})
	}
}

// importedFile は、インポートした録画ファイル。
type importedFile struct {
	Kind   string
	PoolID string
	Path   string
	Size   int64
}

// TestApplyRecordings は、録画済みの番組を、プールを対応付けたディレクトリのファイルと一緒にインポートすることを確認する。
func TestApplyRecordings(t *testing.T) {
	t.Parallel()

	recordedAt := time.Date(2026, 10, 3, 12, 30, 0, 0, time.UTC)
	f := newApplyFixture(t)
	snapshot := emptySnapshot()
	// タグ 2 と 3 は、前後の空白を落とすと同じ名前になる。
	snapshot.Tags = []*epgstation.Tag{
		{ID: 1, Name: animeTag, Color: "#ff0000"}, {ID: 2, Name: " こたつ ", Color: "#00ff00"}, {ID: 3, Name: kotatsu, Color: "#0000ff"},
	}
	recording := func(id int64) *epgstation.Recording {
		return &epgstation.Recording{
			ID: id, ChannelID: channelID, StartAt: recordedAt, EndAt: recordedAt.Add(30 * time.Minute), Name: programName, Description: mikan,
			Genres: []*epgstation.Genre{}, TagIDs: []int64{},
			Files: []*epgstation.VideoFile{{ID: id, ParentDirectoryName: recordedDirectory, FilePath: "a.m2ts", Type: epgstation.VideoFileTypeTS, Name: "TS", Size: 1}},
		}
	}
	full := recording(1)
	full.ProgramID = new(int64(programID))
	full.IsProtected = true
	full.Extended = map[string]string{contentHeading: content, castHeading: cast}
	// 小分類のないジャンルは、Mirakurun が lv2 を返さなかった番組と同じく、小分類を 0 にする。
	full.Genres = []*epgstation.Genre{{Genre: 7, SubGenre: new(1)}, {Genre: 5, SubGenre: nil}}
	full.Drop = &epgstation.DropLog{ErrorCount: 1, DropCount: 2, ScramblingCount: 3}
	// 同じタグを 2 度付けても、Kotatsu では 1 つのタグにまとめ、インポートを止めない。存在しないタグ 4 は付けない。
	full.TagIDs = []int64{1, 1, 2, 3, 4}
	full.Files = []*epgstation.VideoFile{
		{ID: 1, ParentDirectoryName: recordedDirectory, FilePath: "こたつ特集.m2ts", Type: epgstation.VideoFileTypeTS, Name: "TS", Size: 100},
		{ID: 2, ParentDirectoryName: encodedDirectory, FilePath: encodedFile, Type: epgstation.VideoFileTypeEncoded, Name: encodeName, Size: 50},
		{ID: 3, ParentDirectoryName: animeDirectory, FilePath: encodedFile, Type: epgstation.VideoFileTypeEncoded, Name: "H.265", Size: 40},
	}
	clean := recording(2)
	clean.Files[0].FilePath = cleanFile
	inProgress := recording(3)
	inProgress.IsRecording = true
	unmapped := recording(4)
	unmapped.Files[0].ParentDirectoryName = animeDirectory
	missingService := recording(5)
	missingService.ChannelID = missingServiceID
	// 別の録画と同じファイルを指す録画は、Kotatsu のファイルの一意性に反するので飛ばす。
	sameFile := recording(6)
	sameFile.Files[0].FilePath = cleanFile
	// ドロップがなければ、エラーやスクランブルがあっても、Kotatsu の録画と同じく完了にする。
	noDrops := recording(7)
	noDrops.Files[0].FilePath = "no-drops.m2ts"
	noDrops.Drop = &epgstation.DropLog{ErrorCount: 1, DropCount: 0, ScramblingCount: 1}
	// エンコード済みのファイルしかない録画は、インポートするが、解析するものがない。
	encodedOnly := recording(8)
	encodedOnly.Files[0] = &epgstation.VideoFile{
		ID: 8, ParentDirectoryName: encodedDirectory, FilePath: "encoded-only.mp4", Type: epgstation.VideoFileTypeEncoded, Name: encodeName, Size: 1,
	}
	snapshot.Recordings = []*epgstation.Recording{full, clean, inProgress, unmapped, missingService, sameFile, noDrops, encodedOnly}

	result := f.apply(t, snapshot)
	assert.Equal(t, map[epgstation.Kind]int{epgstation.KindRecorded: 4}, result.Imported)
	reasons := map[int64]string{}
	for _, skipped := range result.Skipped {
		reasons[skipped.SourceID] = skipped.Reason
	}
	assert.Len(t, reasons, 4)
	assert.Equal(t, "the program is still being recorded", reasons[3])
	assert.Equal(t, "no file is in a directory mapped to a pool", reasons[4])
	assert.Equal(t, "service 3273601025 is not in Kotatsu", reasons[5])
	assert.Contains(t, reasons[6], "duplicate key value violates unique constraint")

	// TS のある録画だけ、インデックスと集計を作るジョブを、重いジョブのキューに投入する。飛ばした録画のジョブは、巻き戻して残さない。
	// 新しく録った録画のジョブより後に回すよう、優先度を下げる (#551)。
	rows, err := f.pool.Query(t.Context(), "SELECT queue, priority, (args->>'recordingId')::uuid FROM river_job WHERE kind = 'recording_analyze'")
	require.NoError(t, err)
	type queuedJob struct {
		Queue       string
		Priority    int16
		RecordingID uuid.UUID
	}
	queued, err := pgx.CollectRows(rows, pgx.RowToStructByPos[queuedJob])
	require.NoError(t, err)
	sourceIDs := []int64{1, 2, 7}
	want := make([]queuedJob, 0, len(sourceIDs))
	for _, sourceID := range sourceIDs {
		want = append(want, queuedJob{Queue: jobs.QueueMedia, Priority: jobs.PriorityImported, RecordingID: f.targetOf(t, epgstation.KindRecorded, sourceID)})
	}
	assert.ElementsMatch(t, want, queued)

	type importedRecording struct {
		ServiceID     int64
		EventID       *int64
		Name          string
		Description   string
		StartAt       time.Time
		EndAt         time.Time
		State         string
		Protected     bool
		Drops         int64
		Errors        int64
		Scrambled     int64
		RecordedFrom  time.Time
		RecordedUntil *time.Time
		Extended      map[string]string
		Genres        []*domain.Genre
	}
	tests := []struct {
		name     string
		sourceID int64
		want     *importedRecording
		files    []*importedFile
		tags     []string
	}{
		{
			name: "ドロップのある録画は、状態をドロップありにする", sourceID: 1,
			want: &importedRecording{
				ServiceID: channelID, EventID: new(int64(eventID)), Name: programName, Description: mikan,
				StartAt: recordedAt, EndAt: recordedAt.Add(30 * time.Minute), State: "completed_with_errors", Protected: true,
				Drops: 2, Errors: 1, Scrambled: 3, RecordedFrom: recordedAt, RecordedUntil: new(recordedAt.Add(30 * time.Minute)),
				Extended: map[string]string{contentHeading: content, castHeading: cast},
				Genres:   []*domain.Genre{{Lv1: 7, Lv2: 1, Un1: 0, Un2: 0}, {Lv1: 5, Lv2: 0, Un1: 0, Un2: 0}},
			},
			files: []*importedFile{
				{Kind: "other", PoolID: encodedPool, Path: encodedFile, Size: 50},
				{Kind: segmentKind, PoolID: mainPool, Path: "こたつ特集.m2ts", Size: 100},
			},
			tags: []string{kotatsu, animeTag},
		},
		{
			name: "ドロップの集計がない録画は、完了にする", sourceID: 2,
			want: &importedRecording{
				ServiceID: channelID, EventID: nil, Name: programName, Description: mikan,
				StartAt: recordedAt, EndAt: recordedAt.Add(30 * time.Minute), State: "completed", Protected: false,
				Drops: 0, Errors: 0, Scrambled: 0, RecordedFrom: recordedAt, RecordedUntil: new(recordedAt.Add(30 * time.Minute)),
				Extended: map[string]string{}, Genres: []*domain.Genre{},
			},
			files: []*importedFile{{Kind: segmentKind, PoolID: mainPool, Path: cleanFile, Size: 1}},
			tags:  []string{},
		},
		{
			name: "ドロップのない録画は、エラーやスクランブルがあっても完了にする", sourceID: 7,
			want: &importedRecording{
				ServiceID: channelID, EventID: nil, Name: programName, Description: mikan,
				StartAt: recordedAt, EndAt: recordedAt.Add(30 * time.Minute), State: "completed", Protected: false,
				Drops: 0, Errors: 1, Scrambled: 1, RecordedFrom: recordedAt, RecordedUntil: new(recordedAt.Add(30 * time.Minute)),
				Extended: map[string]string{}, Genres: []*domain.Genre{},
			},
			files: []*importedFile{{Kind: segmentKind, PoolID: mainPool, Path: "no-drops.m2ts", Size: 1}},
			tags:  []string{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			recordingID := f.targetOf(t, epgstation.KindRecorded, tt.sourceID)
			rows, err := f.pool.Query(t.Context(), `SELECT service_id, event_id, name, description, start_at, end_at, state, protected,
				drops, errors, scrambled, recorded_from, recorded_until, extended, genres FROM recordings WHERE id = $1`, recordingID)
			require.NoError(t, err)
			got, err := pgx.CollectExactlyOneRow(rows, pgx.RowToAddrOfStructByPos[importedRecording])
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
			var name string
			var series *string
			require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT name, series FROM recordings WHERE id = $1", recordingID).Scan(&name, &series))
			assert.Equal(t, new(episode.SeriesOf(name)), series)

			rows, err = f.pool.Query(t.Context(), "SELECT kind, pool_id, path, size FROM recording_files WHERE recording_id = $1 ORDER BY kind", recordingID)
			require.NoError(t, err)
			files, err := pgx.CollectRows(rows, pgx.RowToAddrOfStructByPos[importedFile])
			require.NoError(t, err)
			assert.Equal(t, tt.files, files)

			rows, err = f.pool.Query(t.Context(), `SELECT t.name FROM recording_tags rt JOIN tags t ON t.id = rt.tag_id
				WHERE rt.recording_id = $1`, recordingID)
			require.NoError(t, err)
			tags, err := pgx.CollectRows(rows, pgx.RowTo[string])
			require.NoError(t, err)
			assert.ElementsMatch(t, tt.tags, tags)
		})
	}
}

// TestApplyHistories は、録画履歴を、正規化した番組名と一緒にインポートすることを確認する。
func TestApplyHistories(t *testing.T) {
	t.Parallel()

	f := newApplyFixture(t)
	endAt := time.Date(2026, 10, 3, 13, 0, 0, 0, time.UTC)
	snapshot := emptySnapshot()
	snapshot.Histories = []*epgstation.RecordedHistory{
		{ID: 1, Name: "[新]こたつ特集 #1", ChannelID: channelID, EndAt: endAt},
		{ID: 2, Name: "こたつ特集 #2", ChannelID: missingServiceID, EndAt: endAt},
	}

	result := f.apply(t, snapshot)
	assert.Equal(t, map[epgstation.Kind]int{epgstation.KindRecordedHistory: 1}, result.Imported)
	assert.Equal(t, []*epgstation.Skipped{
		{Kind: epgstation.KindRecordedHistory, SourceID: 2, Reason: "service 3273601025 is not in Kotatsu"},
	}, result.Skipped)

	type history struct {
		ServiceID int64
		TitleKey  string
		Name      string
		// Series は、前のエピソードを録らない (#1499) ときに引く、番組名から読んだシリーズ名。
		Series  *string
		StartAt time.Time
		EndAt   time.Time
	}
	rows, err := f.pool.Query(t.Context(), "SELECT service_id, title_key, name, series, start_at, end_at FROM recording_history WHERE id = $1",
		f.targetOf(t, epgstation.KindRecordedHistory, 1))
	require.NoError(t, err)
	got, err := pgx.CollectExactlyOneRow(rows, pgx.RowToAddrOfStructByPos[history])
	require.NoError(t, err)
	assert.Equal(t, &history{
		ServiceID: channelID, TitleKey: rule.TitleKey("[新]こたつ特集 #1"), Name: "[新]こたつ特集 #1", Series: new("こたつ特集"), StartAt: endAt, EndAt: endAt,
	}, got)
}

// TestApplyIsIdempotent は、同じデータを 2 度インポートしても、前にインポートしたものを作り直さないことを確認する。
func TestApplyIsIdempotent(t *testing.T) {
	t.Parallel()

	f := newApplyFixture(t)
	now := f.clock.Now()
	snapshot := emptySnapshot()
	snapshot.Rules = []*epgstation.Rule{baseRule()}
	snapshot.ManualReserves = []*epgstation.Reserve{{
		ID: 1, IsTimeSpecified: true, ChannelID: channelID, ChannelType: "GR", StartAt: now.Add(time.Hour), EndAt: now.Add(2 * time.Hour),
		Name: programName, TagIDs: []int64{},
	}}
	snapshot.Recordings = []*epgstation.Recording{{
		ID: 1, ChannelID: channelID, StartAt: now.Add(-time.Hour), EndAt: now, Name: programName, Genres: []*epgstation.Genre{}, TagIDs: []int64{},
		Files: []*epgstation.VideoFile{{ID: 1, ParentDirectoryName: recordedDirectory, FilePath: "a.m2ts", Type: epgstation.VideoFileTypeTS, Name: "TS", Size: 1}},
	}}
	snapshot.Histories = []*epgstation.RecordedHistory{{ID: 1, Name: programName, ChannelID: channelID, EndAt: now}}
	all := map[epgstation.Kind]int{
		epgstation.KindRule: 1, epgstation.KindReserve: 1, epgstation.KindRecorded: 1, epgstation.KindRecordedHistory: 1,
	}

	first := f.apply(t, snapshot)
	assert.Equal(t, all, first.Imported)
	assert.Empty(t, first.AlreadyImported)

	second := f.apply(t, snapshot)
	assert.Empty(t, second.Imported)
	assert.Equal(t, all, second.AlreadyImported)
	assert.Empty(t, second.Skipped)
	var counts [4]int
	require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM rules), (SELECT count(*) FROM reservations),
		(SELECT count(*) FROM recordings), (SELECT count(*) FROM recording_history)`).Scan(&counts[0], &counts[1], &counts[2], &counts[3]))
	assert.Equal(t, [4]int{1, 1, 1, 1}, counts)
	// 録画を解析するジョブも、2 度目のインポートでは投入しない。
	var analyses int
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT count(*) FROM river_job WHERE kind = 'recording_analyze'").Scan(&analyses))
	assert.Equal(t, 1, analyses)
}

// anotherSnapshot は、ID が 1 の、ルール、番組予約、録画、録画履歴を 1 件ずつ持つスナップショット。offset だけ、録画と録画履歴の時刻をずらす。
func anotherSnapshot(now time.Time, file string, offset time.Duration) *epgstation.Snapshot {
	s := emptySnapshot()
	s.Rules = []*epgstation.Rule{baseRule()}
	s.ManualReserves = []*epgstation.Reserve{{
		ID: 1, ProgramID: new(int64(programID)), ChannelID: channelID, ChannelType: "GR", StartAt: now.Add(2 * time.Hour), EndAt: now.Add(150 * time.Minute),
		Name: programName, TagIDs: []int64{},
	}}
	s.Recordings = []*epgstation.Recording{{
		ID: 1, ChannelID: channelID, StartAt: now.Add(offset - time.Hour), EndAt: now.Add(offset), Name: programName, Genres: []*epgstation.Genre{}, TagIDs: []int64{},
		Files: []*epgstation.VideoFile{{ID: 1, ParentDirectoryName: recordedDirectory, FilePath: file, Type: epgstation.VideoFileTypeTS, Name: "TS", Size: 1}},
	}}
	s.Histories = []*epgstation.RecordedHistory{{ID: 1, Name: programName, ChannelID: channelID, EndAt: now.Add(offset)}}

	return s
}

// TestApplyFromAnotherInstance は、別の EPGStation の、ID が重なるデータを、名前を付けてインポートできることを確認する (#3300)。
func TestApplyFromAnotherInstance(t *testing.T) {
	t.Parallel()

	f := newApplyFixture(t)
	now := f.clock.Now()
	f.apply(t, anotherSnapshot(now, "a.m2ts", 0))

	other := anotherSnapshot(now, "b.m2ts", -24*time.Hour)
	other.ManualReserves = []*epgstation.Reserve{}
	all := map[epgstation.Kind]int{epgstation.KindRule: 1, epgstation.KindRecorded: 1, epgstation.KindRecordedHistory: 1}
	first := f.applyFrom(t, "living", other)
	assert.Equal(t, all, first.Imported)
	assert.Empty(t, first.AlreadyImported)
	assert.Empty(t, first.Mismatched)

	// 同じ名前でもう一度インポートしても、二重に作らない。
	second := f.applyFrom(t, "living", other)
	assert.Empty(t, second.Imported)
	assert.Equal(t, all, second.AlreadyImported)
	assert.Empty(t, second.Mismatched)
}

// TestApplyReportsMismatch は、前にインポートしたものと ID が同じで、局か開始が違うデータを、結果に出すことを確認する (#3300)。
func TestApplyReportsMismatch(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// edit は、1 度目のインポートの後に、Kotatsu で行う操作。
		edit string
		// change は、2 度目にインポートするデータの変更。
		change func(s *epgstation.Snapshot)
		want   []*epgstation.Mismatched
	}{
		{name: "同じデータ", change: func(*epgstation.Snapshot) {}, want: []*epgstation.Mismatched{}},
		{
			name: "Kotatsu で録画の番組名を変えた", edit: "UPDATE recordings SET name = 'みかん'",
			change: func(*epgstation.Snapshot) {}, want: []*epgstation.Mismatched{},
		},
		{
			name: "開始が違う",
			change: func(s *epgstation.Snapshot) {
				s.Recordings[0].StartAt = s.Recordings[0].StartAt.Add(-time.Minute)
				s.Histories[0].EndAt = s.Histories[0].EndAt.Add(-time.Minute)
			},
			want: []*epgstation.Mismatched{{Kind: epgstation.KindRecorded, SourceID: 1}, {Kind: epgstation.KindRecordedHistory, SourceID: 1}},
		},
		{
			name: "局が違う",
			change: func(s *epgstation.Snapshot) {
				s.ManualReserves[0].ProgramID = new(int64(missingServiceID*100000 + programID%100000))
				s.Recordings[0].ChannelID, s.Histories[0].ChannelID = missingServiceID, missingServiceID
			},
			want: []*epgstation.Mismatched{
				{Kind: epgstation.KindReserve, SourceID: 1}, {Kind: epgstation.KindRecorded, SourceID: 1}, {Kind: epgstation.KindRecordedHistory, SourceID: 1},
			},
		},
		{
			name:   "予約の番組が違う",
			change: func(s *epgstation.Snapshot) { s.ManualReserves[0].ProgramID = new(int64(programID + 1)) },
			want:   []*epgstation.Mismatched{{Kind: epgstation.KindReserve, SourceID: 1}},
		},
		{
			name:   "番組予約が時刻予約になった",
			change: func(s *epgstation.Snapshot) { s.ManualReserves[0].IsTimeSpecified = true },
			want:   []*epgstation.Mismatched{{Kind: epgstation.KindReserve, SourceID: 1}},
		},
		{
			// 予約は、局の ID ではなく、番組の ID から求めた局で作っている。
			name:   "番組予約の局の ID だけが違う",
			change: func(s *epgstation.Snapshot) { s.ManualReserves[0].ChannelID = missingServiceID },
			want:   []*epgstation.Mismatched{},
		},
		{
			name: "インポートした録画を消した", edit: "DELETE FROM recordings",
			change: func(s *epgstation.Snapshot) { s.Recordings[0].StartAt = s.Recordings[0].StartAt.Add(-time.Minute) },
			want:   []*epgstation.Mismatched{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newApplyFixture(t)
			s := anotherSnapshot(f.clock.Now(), "a.m2ts", 0)
			f.apply(t, s)
			if tt.edit != "" {
				_, err := f.pool.Exec(t.Context(), tt.edit)
				require.NoError(t, err)
			}

			tt.change(s)
			result := f.apply(t, s)
			assert.Equal(t, tt.want, result.Mismatched)
			assert.Empty(t, result.Imported)
			assert.Equal(t, map[epgstation.Kind]int{
				epgstation.KindRule: 1, epgstation.KindReserve: 1, epgstation.KindRecorded: 1, epgstation.KindRecordedHistory: 1,
			}, result.AlreadyImported)
		})
	}
}

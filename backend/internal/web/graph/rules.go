package graph

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"
	"uuid"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/domain/match"
	"github.com/SlashNephy/kotatsu/internal/lib/clientinfo"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/auth"
	"github.com/SlashNephy/kotatsu/internal/usecase/rule"
	"github.com/SlashNephy/kotatsu/internal/web/graph/model"
)

// RuleURL は、ルールの編集画面のパスを返す。止まったルールの通知を押したときに開く (設計書 6.2、#3276)。
func RuleURL(ruleID uuid.UUID) string {
	return "/rules/" + GlobalID(ruleType, ruleID.String())
}

const (
	ruleType = "Rule"
	// maxRules は、ルールを件数で分けて読むときに、一度に返す件数の上限。
	// 1 件の項目が多いので、すべての項目を選んでもクエリの複雑度の上限 (DefaultMaxComplexity) に収まる件数にする。
	maxRules = 50
)

type userAgentKey struct{}

// scheduler は、ルールと予約を変える操作者を返す。視聴者ロールのユーザーには許さない (設計書 9.7)。
// 監査ログに残すため、送信元の IP アドレスと User-Agent も持たせる。
func scheduler(ctx context.Context) (*audit.Actor, error) {
	principal, err := viewer(ctx)
	if err != nil {
		return nil, err
	}
	if !principal.Role.Can(domain.PermissionManageSchedule) {
		return nil, NewError(CodeForbidden, "viewers cannot change rules and reservations")
	}

	return actorOf(ctx, principal), nil
}

// actorOf は、ログイン中のユーザーの操作者を返す。監査ログに残すため、送信元の IP アドレスと User-Agent も持たせる。
func actorOf(ctx context.Context, principal *auth.Principal) *audit.Actor {
	actor := audit.User(principal.UserID)
	actor.Client = principal.OAuthClientID
	if client := clientinfo.From(ctx); client != nil {
		actor.SourceIP = client.IP
	}
	if userAgent, ok := ctx.Value(userAgentKey{}).(string); ok {
		actor.UserAgent = userAgent
	}

	return actor
}

// parseRuleID は、Rule の ID から、ルールの ID を取り出す。
func parseRuleID(globalID string) (uuid.UUID, error) {
	typeName, raw, err := ParseGlobalID(globalID)
	if err != nil || typeName != ruleType {
		return uuid.Nil(), NewError(CodeBadUserInput, "invalid rule ID")
	}
	ruleID, err := uuid.Parse(raw)
	if err != nil {
		return uuid.Nil(), NewError(CodeBadUserInput, "invalid rule ID")
	}

	return ruleID, nil
}

// toRuleInput は、GraphQL のルールの内容を、ルールの入力にする。内容の検証は rule が行う。
func toRuleInput(in *model.RuleInput) (*rule.Input, error) {
	conditions, err := toConditions(in.Conditions)
	if err != nil {
		return nil, err
	}
	// groupId を省いたら、今のグループを残す。null なら、どのグループにも入れない (#1493)。
	groupGlobalID, groupGiven := in.GroupID.ValueOK()
	var groupID *uuid.UUID
	if groupGiven && groupGlobalID != nil {
		parsed, err := parseRuleGroupID(*groupGlobalID)
		if err != nil {
			return nil, err
		}
		groupID = &parsed
	}

	return &rule.Input{
		Name:                in.Name,
		Memo:                in.Memo,
		Enabled:             in.Enabled,
		Conditions:          conditions,
		Overrides:           toOverrides(in.Settings),
		ValidFrom:           in.ValidFrom,
		ValidUntil:          in.ValidUntil,
		AvoidDuplicates:     in.AvoidDuplicates,
		DuplicateWindowDays: in.DuplicateWindowDays,
		FollowEventRelay:    in.FollowEventRelay,
		BundleSameEpisodes:  in.BundleSameEpisodes,
		SkipEarlierEpisodes: in.SkipEarlierEpisodes,
		GroupID:             groupID,
		KeepGroup:           !groupGiven,
	}, nil
}

// toOverrides は、録画設定の上書きの入力を、予約の録画設定の上書きにする。省いたら何も上書きしない。
func toOverrides(in *model.RecordingSettingsOverridesInput) *domain.RecordingOverrides {
	if in == nil {
		return &domain.RecordingOverrides{PoolID: nil, FileNameTemplate: nil, StartMarginSeconds: nil, EndMarginSeconds: nil, Priority: nil, JoinSegments: nil, DetectCM: nil, GenerateCaptions: nil, TranscodePreset: nil, TranscodeFrameRate: nil, CMDetector: nil}
	}

	return &domain.RecordingOverrides{
		PoolID:             in.PoolID,
		FileNameTemplate:   in.FileNameTemplate,
		StartMarginSeconds: in.StartMarginSeconds,
		EndMarginSeconds:   in.EndMarginSeconds,
		Priority:           in.Priority,
		JoinSegments:       in.JoinSegments,
		DetectCM:           in.DetectCM,
		GenerateCaptions:   in.GenerateCaptions,
		TranscodePreset:    in.TranscodePreset,
		TranscodeFrameRate: in.TranscodeFrameRate,
		CMDetector:         cmDetectorName(in.CMDetector),
	}
}

func toOverridesModel(o *domain.RecordingOverrides) *model.RecordingSettingsOverrides {
	if o == nil {
		return &model.RecordingSettingsOverrides{PoolID: nil, FileNameTemplate: nil, StartMarginSeconds: nil, EndMarginSeconds: nil, Priority: nil, JoinSegments: nil, DetectCM: nil, GenerateCaptions: nil, TranscodePreset: nil, TranscodeFrameRate: nil, CMDetector: nil}
	}

	return &model.RecordingSettingsOverrides{
		PoolID:             o.PoolID,
		FileNameTemplate:   o.FileNameTemplate,
		StartMarginSeconds: o.StartMarginSeconds,
		EndMarginSeconds:   o.EndMarginSeconds,
		Priority:           o.Priority,
		JoinSegments:       o.JoinSegments,
		DetectCM:           o.DetectCM,
		GenerateCaptions:   o.GenerateCaptions,
		TranscodePreset:    o.TranscodePreset,
		TranscodeFrameRate: o.TranscodeFrameRate,
		CMDetector:         cmDetectorModel(o.CMDetector),
	}
}

// toRules は、ルールを GraphQL の型にする。作成者と更新者は、まとめて引く。
func toRules(ctx context.Context, rules ...*rule.Rule) ([]*model.Rule, error) {
	ids := make([]*uuid.UUID, 0, 2*len(rules))
	for _, r := range rules {
		ids = append(ids, r.CreatedBy, r.UpdatedBy)
	}
	byID, err := users(ctx, ids...)
	if err != nil {
		return nil, err
	}

	models := make([]*model.Rule, 0, len(rules))
	for _, r := range rules {
		m := toRule(r)
		m.CreatedBy, m.UpdatedBy = userOf(byID, r.CreatedBy), userOf(byID, r.UpdatedBy)
		models = append(models, m)
	}

	return models, nil
}

// ruleCursor は、ルールのページを送るカーソル。最後に返したルールを作った日時と ID。
type ruleCursor struct {
	CreatedAt time.Time `json:"createdAt"`
	ID        uuid.UUID `json:"id"`
}

// listRules は、ルールを作った順に first 件まで返す。
func (r *Resolver) listRules(ctx context.Context, first int, after *string) (*model.RuleConnection, error) {
	if first < 1 || first > maxRules {
		return nil, NewError(CodeBadUserInput, fmt.Sprintf("first must be between 1 and %d", maxRules))
	}
	var position *rule.Position
	if after != nil {
		var cursor ruleCursor
		if err := DecodeCursor(*after, &cursor); err != nil {
			return nil, NewError(CodeBadUserInput, "invalid cursor")
		}
		position = &rule.Position{CreatedAt: cursor.CreatedAt, ID: cursor.ID}
	}
	// 次のページがあるかを知るため、1 件多く読む。
	found, err := r.rules.ListPage(ctx, r.db, position, int32(first+1))
	if err != nil {
		return nil, err
	}
	hasNext := len(found) > first
	found = found[:min(len(found), first)]
	models, err := toRules(ctx, found...)
	if err != nil {
		return nil, err
	}
	edges := make([]*model.RuleEdge, 0, len(models))
	for i, m := range models {
		cursor, err := EncodeCursor(ruleCursor{CreatedAt: found[i].CreatedAt, ID: found[i].ID})
		if err != nil {
			return nil, err
		}
		edges = append(edges, &model.RuleEdge{Cursor: cursor, Node: m})
	}
	info := &model.PageInfo{HasNextPage: hasNext, HasPreviousPage: after != nil, StartCursor: nil, EndCursor: nil}
	if len(edges) > 0 {
		info.StartCursor, info.EndCursor = &edges[0].Cursor, &edges[len(edges)-1].Cursor
	}

	return &model.RuleConnection{Edges: edges, PageInfo: info}, nil
}

// toRuleModel は、ルール 1 件を GraphQL の型にする。
func toRuleModel(ctx context.Context, r *rule.Rule) (*model.Rule, error) {
	models, err := toRules(ctx, r)
	if err != nil {
		return nil, err
	}

	return models[0], nil
}

func toRule(r *rule.Rule) *model.Rule {
	return &model.Rule{
		ID:                  GlobalID(ruleType, r.ID.String()),
		Key:                 r.ID,
		Name:                r.Name,
		Memo:                r.Memo,
		Enabled:             r.Enabled,
		Conditions:          toProgramConditions(r.Conditions),
		Settings:            toOverridesModel(r.Overrides),
		ValidFrom:           r.ValidFrom,
		ValidUntil:          r.ValidUntil,
		AvoidDuplicates:     r.AvoidDuplicates,
		DuplicateWindowDays: r.DuplicateWindowDays,
		FollowEventRelay:    r.FollowEventRelay,
		BundleSameEpisodes:  r.BundleSameEpisodes,
		SkipEarlierEpisodes: r.SkipEarlierEpisodes,
		CreatedAt:           r.CreatedAt,
		CreatedBy:           nil,
		UpdatedAt:           r.UpdatedAt,
		UpdatedBy:           nil,
		GroupKey:            r.GroupID,
	}
}

// ruleActivity は、ルールが止まったか終わっていれば、その状態を返す。どちらでもなければ nil を返す (#3276)。
func (r *Resolver) ruleActivity(ctx context.Context, obj *model.Rule) (*model.RuleActivity, error) {
	activity, err := loadersFrom(ctx).RuleActivities.Load(ctx, obj.Key)()
	if err != nil || activity == nil {
		return nil, err
	}
	services, err := r.loadServices(ctx, []int64{activity.Last.ServiceID})
	if err != nil {
		return nil, err
	}
	last := &model.RuleLastRecorded{Service: nil, Name: activity.Last.Name, RuleKeyword: domain.RuleKeyword(activity.Last.Name), StartAt: activity.Last.StartAt, RecordingID: nil}
	if len(services) > 0 {
		last.Service = services[0]
	}
	if activity.Last.RecordingID != nil {
		last.RecordingID = new(GlobalID(recordingType, activity.Last.RecordingID.String()))
	}

	return &model.RuleActivity{
		State: activity.State, IntervalWeeks: activity.IntervalWeeks, MissedCount: activity.Missed, ExpectedAt: activity.ExpectedAt, LastRecorded: last,
	}, nil
}

func toProgramConditions(c *match.Conditions) *model.ProgramConditions {
	timeRanges := make([]*model.TimeRange, 0, len(c.TimeRanges))
	for _, tr := range c.TimeRanges {
		timeRanges = append(timeRanges, &model.TimeRange{Weekdays: nonNil(tr.Weekdays), StartMinute: tr.StartMinute, DurationMinutes: tr.DurationMinutes})
	}

	return &model.ProgramConditions{
		Keywords:           toKeywordModels(c.Keywords),
		KeywordMatch:       keywordMatchOf(c.KeywordMatch),
		ExcludeKeywords:    toKeywordModels(c.ExcludeKeywords),
		ChannelTypes:       nonNil(c.ChannelTypes),
		Genres:             toGenreConditions(c.Genres),
		ExcludeGenres:      toGenreConditions(c.ExcludeGenres),
		TimeRanges:         timeRanges,
		MinDurationSeconds: c.MinDurationSeconds,
		MaxDurationSeconds: c.MaxDurationSeconds,
		FreeOnly:           c.FreeOnly,
		ServiceKeys:        nonNil(c.ServiceIDs),
		ExcludeServiceKeys: nonNil(c.ExcludeServiceIDs),
		Marks:              nonNil(c.Marks),
		ExcludeMarks:       nonNil(c.ExcludeMarks),
	}
}

func toKeywordModels(keywords []*match.Keyword) []*model.Keyword {
	models := make([]*model.Keyword, 0, len(keywords))
	for _, k := range keywords {
		models = append(models, &model.Keyword{Text: k.Text, Regexp: k.Regexp, CaseSensitive: k.CaseSensitive, Fields: nonNil(k.Fields)})
	}

	return models
}

// rule は、ルールを取得する。
func (r *Resolver) rule(ctx context.Context, globalID string) (*model.Rule, error) {
	ruleID, err := parseRuleID(globalID)
	if err != nil {
		return nil, err
	}
	found, err := r.rules.Get(ctx, r.db, ruleID)
	if err != nil {
		return nil, err
	}

	return toRuleModel(ctx, found)
}

// bulkRules は、ルール ids のそれぞれに apply を行い、見つからないルールは飛ばして数える (#471)。
func (r *Resolver) bulkRules(ctx context.Context, ids []string, apply func(actor *audit.Actor, ruleID uuid.UUID) error) (*model.BulkOperationPayload, error) {
	actor, err := scheduler(ctx)
	if err != nil {
		return nil, err
	}
	if len(ids) > maxBulkOperations {
		return nil, NewError(CodeBadUserInput, fmt.Sprintf("ids must be at most %d", maxBulkOperations))
	}
	ruleIDs := make([]uuid.UUID, 0, len(ids))
	for _, globalID := range ids {
		ruleID, err := parseRuleID(globalID)
		if err != nil {
			return nil, err
		}
		ruleIDs = append(ruleIDs, ruleID)
	}
	payload := &model.BulkOperationPayload{Processed: 0, Skipped: 0}
	for _, ruleID := range ruleIDs {
		err := apply(actor, ruleID)
		switch {
		case errors.Is(err, rule.ErrNotFound):
			payload.Skipped++
		case err != nil:
			return nil, err
		default:
			payload.Processed++
		}
	}

	return payload, nil
}

// setRulesEnabled は、ルール ids をまとめて有効か無効にする。
func (r *Resolver) setRulesEnabled(ctx context.Context, ids []string, enabled bool) (*model.BulkOperationPayload, error) {
	return r.bulkRules(ctx, ids, func(actor *audit.Actor, ruleID uuid.UUID) error {
		_, err := r.rules.SetEnabled(ctx, r.db, actor, ruleID, enabled)

		return err
	})
}

// deleteRules は、ルール ids をまとめて消す。
func (r *Resolver) deleteRules(ctx context.Context, ids []string) (*model.BulkOperationPayload, error) {
	return r.bulkRules(ctx, ids, func(actor *audit.Actor, ruleID uuid.UUID) error {
		return r.rules.Delete(ctx, r.db, actor, ruleID)
	})
}

// recordingRule は、録画を始めたときに一致していたルールを取得する。ルールを消していれば null を返す (#468)。
func (r *Resolver) recordingRule(ctx context.Context, recording *model.Recording) (*model.Rule, error) {
	var found *rule.Rule
	var err error
	if recording.RuleKey != nil {
		found, err = r.rules.Get(ctx, r.db, *recording.RuleKey)
		if errors.Is(err, rule.ErrNotFound) {
			// 消したルールは null で返し、名前は ruleName で出す。
			found, err = nil, nil
		}
	}
	if err != nil || found == nil {
		return nil, err
	}

	return toRuleModel(ctx, found)
}

// ruleWarnings は、保存する前のルールの、照合を重くする書き方を返す (#904)。ログインしたユーザーにだけ返す。
func (r *Resolver) ruleWarnings(ctx context.Context, in *model.RuleInput) ([]*model.RuleWarning, error) {
	if _, err := viewer(ctx); err != nil {
		return nil, err
	}
	input, err := toRuleInput(in)
	if err != nil {
		return nil, err
	}
	refs := match.UnfilterableKeywords(input.Conditions)
	warnings := make([]*model.RuleWarning, 0, len(refs))
	for _, ref := range refs {
		warnings = append(warnings, &model.RuleWarning{Kind: model.RuleWarningKindUnfilterableRegexp, Exclude: ref.Exclude, Index: ref.Index})
	}

	return warnings, nil
}

// previewRule は、保存する前のルールに一致する番組を、開始時刻の順に返す。
// ルールの照合 (rule.Engine) と同じく、放送が始まった番組、終了時刻が未定の番組、ルールの有効期間の外の番組は含めない。
func (r *Resolver) previewRule(ctx context.Context, in *model.RuleInput, first int, after *string) (*model.ProgramConnection, error) {
	if first < 1 || first > maxSearchResults {
		return nil, NewError(CodeBadUserInput, fmt.Sprintf("first must be between 1 and %d", maxSearchResults))
	}
	input, err := toRuleInput(in)
	if err != nil {
		return nil, err
	}
	if input.ValidFrom != nil && input.ValidUntil != nil && !input.ValidFrom.Before(*input.ValidUntil) {
		return nil, NewError(CodeBadUserInput, "validFrom must be before validUntil")
	}
	matcher, err := match.Compile(input.Conditions, r.location)
	if err != nil {
		return nil, NewError(CodeBadUserInput, err.Error())
	}

	params, err := r.searchParams(input.Conditions, nil, after)
	if err != nil {
		return nil, err
	}
	// 今より後に始まる番組だけを読む。開始時刻が今と同じ番組も、サービスと eventId を最大にして除く。
	// そのときは、カーソルの続きではなくなる。
	resumed := after != nil
	if now := r.clock.Now(); !params.AfterStartAt.After(now) {
		params.AfterStartAt, params.AfterServiceID, params.AfterEventID = now, math.MaxInt64, math.MaxInt64
		resumed = false
	}
	accept := func(startAt time.Time, endUndecided bool) bool {
		return !endUndecided &&
			(input.ValidFrom == nil || !startAt.Before(*input.ValidFrom)) &&
			(input.ValidUntil == nil || startAt.Before(*input.ValidUntil))
	}
	edges, hasNext, err := r.collect(ctx, matcher, accept, params, first, resumed)
	if err != nil {
		return nil, err
	}

	return &model.ProgramConnection{Edges: edges, PageInfo: pageInfo(edges, hasNext, after != nil)}, nil
}

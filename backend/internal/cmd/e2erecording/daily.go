package main

import (
	"context"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/SlashNephy/kotatsu/internal/domain/match"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/testutil/faketuner"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/rule"
)

const (
	// dailyEventID は、daily-program で録る番組の eventId。
	dailyEventID = 40009
	// dailyRecordFor は、daily-program の番組の長さ。ルールが予約して録り終えることを見るだけなので、短くする。
	dailyRecordFor = 30 * time.Second
)

// dailyProgram は、毎日同じ番組名とサブタイトルで流れ、話数のない番組を、前の日に録画済みでも、同じエピソードをまとめるルールが
// 予約し、録り終えることを確認する (設計書 4.4)。
// 止まったルールを見分けるのに使う、ルールに最後に一致した放送と、ルールで録った録画が残ることも確認する (設計書 4.3)。
func dailyProgram(ctx context.Context, s *stack) error {
	serviceID, err := s.startRecordingStack(ctx)
	if err != nil {
		return err
	}
	const name = "E2E の灯台「あさの霧笛」"
	startAt := time.Now().Add(leadTime).Truncate(time.Second)
	recordedAt := startAt.Add(-24 * time.Hour)
	if err := s.exec(ctx, `INSERT INTO recording_history (id, service_id, title_key, name, start_at, end_at, created_at)
		VALUES (gen_random_uuid(), $1, $2, $3, $4, $5, $5)`, serviceID, rule.TitleKey(name), name, recordedAt, recordedAt.Add(dailyRecordFor)); err != nil {
		return err
	}
	clk := clock.Real{}
	created, err := rule.NewRules(clk, audit.NewRecorder(clk)).Create(ctx, s.pool, audit.System("e2e"), &rule.Input{
		Name: name, Memo: "", Enabled: true,
		Conditions: &match.Conditions{
			Keywords:     []*match.Keyword{{Text: name, Regexp: false, CaseSensitive: false, Fields: []match.Field{match.FieldName}}},
			ServiceIDs:   []int64{serviceID},
			KeywordMatch: "", ExcludeKeywords: nil, ChannelTypes: nil, ExcludeServiceIDs: nil, Genres: nil, ExcludeGenres: nil, TimeRanges: nil,
			MinDurationSeconds: nil, MaxDurationSeconds: nil, FreeOnly: false, Marks: nil, ExcludeMarks: nil,
		},
		Overrides: nil, ValidFrom: nil, ValidUntil: nil, AvoidDuplicates: false, DuplicateWindowDays: nil, FollowEventRelay: false,
		BundleSameEpisodes: true, SkipEarlierEpisodes: false, GroupID: nil, KeepGroup: false,
	})
	if err != nil {
		return fmt.Errorf("failed to create the rule: %w", err)
	}
	network, service := int(serviceID/serviceIDBase), int(serviceID%serviceIDBase)
	s.fake.AddProgram(&faketuner.Program{
		ID: faketuner.ProgramID(network, service, dailyEventID), EventID: dailyEventID, ServiceID: service, NetworkID: network,
		StartAt: startAt.UnixMilli(), Duration: dailyRecordFor.Milliseconds(), IsFree: true,
		Name: name, Description: "", Extended: nil, Audios: nil, Video: nil, Series: nil,
		RelatedItems: []*faketuner.RelatedItem{},
	})

	rec := &recording{reservationID: uuid.UUID{}, endAt: startAt.Add(dailyRecordFor), holder: ""}
	err = s.eventually(ctx, "the rule reserves the program", stepTimeout, func(ctx context.Context) (bool, error) {
		err := s.pool.QueryRow(ctx, "SELECT id FROM reservations WHERE service_id = $1 AND event_id = $2 AND kind = 'rule'", serviceID, dailyEventID).
			Scan(&rec.reservationID)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}

		return err == nil, err
	})
	if err != nil {
		return err
	}
	err = s.eventually(ctx, "a mikan starts recording", leadTime+stepTimeout, func(ctx context.Context) (bool, error) {
		state, err := s.state(ctx, rec)

		return err == nil && state.segments > 0, err
	})
	if err != nil {
		return err
	}

	if err := s.waitForEnd(ctx, rec, []string{stateCompleted, stateCompletedWithErrors}, 1); err != nil {
		return err
	}

	return s.checkRuleActivitySources(ctx, created.ID, startAt)
}

// checkRuleActivitySources は、startAt に始まった放送が、ルールに最後に一致した放送と、ルールで録った録画に残っていることを確認する。
func (s *stack) checkRuleActivitySources(ctx context.Context, ruleID uuid.UUID, startAt time.Time) error {
	var matched, recorded bool
	if err := s.pool.QueryRow(ctx, `SELECT
		EXISTS (SELECT 1 FROM rule_matches WHERE rule_id = $1 AND GREATEST(aired_at, start_at) = $2),
		EXISTS (SELECT 1 FROM recordings WHERE rule_id = $1 AND start_at = $2)`, ruleID, startAt).Scan(&matched, &recorded); err != nil {
		return fmt.Errorf("failed to read the last match and the recording of the rule: %w", err)
	}
	if !matched {
		return errors.New("the last match of the rule was not saved")
	}
	if !recorded {
		return errors.New("the recording does not have the rule")
	}

	return nil
}

package rule

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/SlashNephy/kotatsu/internal/domain/episode"
)

// 判断のテストのルールの名前。rulePlain は、どの設定も入れていないルール。ruleAvoidWeek は、期間を 7 日にして重複を避けるルール。
const (
	rulePlain     = "plain"
	ruleAvoid     = "avoid"
	ruleAvoidWeek = "avoid7"
	ruleBundle    = "bundle"
	ruleEarlier   = "earlier"
)

// decisionProgram は、判断のテストの番組。rules は、一致したルールの名前。
type decisionProgram struct {
	key   programKey
	row   matchableProgram
	rules []string
}

// decisionRules は、名前ごとのルール。
func decisionRules() map[string]*compiledRule {
	return map[string]*compiledRule{
		rulePlain:     {Rule: &Rule{Name: rulePlain}},
		ruleAvoid:     {Rule: &Rule{Name: ruleAvoid, AvoidDuplicates: true}},
		ruleAvoidWeek: {Rule: &Rule{Name: ruleAvoidWeek, AvoidDuplicates: true, DuplicateWindowDays: new(7)}},
		ruleBundle:    {Rule: &Rule{Name: ruleBundle, BundleSameEpisodes: true}},
		ruleEarlier:   {Rule: &Rule{Name: ruleEarlier, SkipEarlierEpisodes: true}},
	}
}

// matchedOf は、番組を、ルールに一致した番組の形にする。
func matchedOf(programs []decisionProgram) map[programKey]*desiredProgram {
	rules := decisionRules()
	matched := map[programKey]*desiredProgram{}
	for _, p := range programs {
		d := &desiredProgram{row: p.row, rules: []*compiledRule{}}
		for _, name := range p.rules {
			d.rules = append(d.rules, rules[name])
		}
		matched[p.key] = d
	}

	return matched
}

// remainingRules は、予約する番組ごとの、残ったルールの名前を返す。
func remainingRules(matched map[programKey]*desiredProgram) map[programKey][]string {
	remaining := map[programKey][]string{}
	for key, d := range matched {
		remaining[key] = ruleNames(d.rules)
	}

	return remaining
}

func ruleNames(rules []*compiledRule) []string {
	names := make([]string, 0, len(rules))
	for _, r := range rules {
		names = append(names, r.Name)
	}

	return names
}

// TestDropDuplicateTitles は、同じ番組名を録画済みの番組から、期間の内なら重複を避けるルールだけを外すことを確認する (設計書 4.4)。
func TestDropDuplicateTitles(t *testing.T) {
	t.Parallel()

	const title = "こたつ特集"
	now := slotBase()
	key := programKey{serviceID: 1, eventID: 10}
	recordedAt := func(service int64, ago time.Duration) map[historyKey]time.Time {
		return map[historyKey]time.Time{{titleKey: title, serviceID: service}: now.Add(-ago)}
	}
	tests := []struct {
		name         string
		rules        []string
		lastRecorded map[historyKey]time.Time
		// want は、残るルール。nil なら、予約しない。
		want []string
		// wantSkipped は、予約しなかった番組に添える、外したルール。
		wantSkipped []string
	}{
		{name: "録画していない", rules: []string{ruleAvoid}, lastRecorded: nil, want: []string{ruleAvoid}},
		{name: "別のサービスで録画した", rules: []string{ruleAvoid}, lastRecorded: recordedAt(2, time.Hour), want: []string{ruleAvoid}},
		{name: "期間を区切らなければ、古い録画でも外す", rules: []string{ruleAvoid}, lastRecorded: recordedAt(1, 5000*day), wantSkipped: []string{ruleAvoid}},
		{name: "ちょうど期間の端", rules: []string{ruleAvoidWeek}, lastRecorded: recordedAt(1, 7*day), wantSkipped: []string{ruleAvoidWeek}},
		{name: "期間より前", rules: []string{ruleAvoidWeek}, lastRecorded: recordedAt(1, 7*day+time.Second), want: []string{ruleAvoidWeek}},
		{name: "重複を避けないルールが残れば予約する", rules: []string{ruleAvoid, rulePlain}, lastRecorded: recordedAt(1, time.Hour), want: []string{rulePlain}},
		{name: "期間はルールごとに見る", rules: []string{ruleAvoid, ruleAvoidWeek}, lastRecorded: recordedAt(1, 8*day), want: []string{ruleAvoidWeek}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			program := decisionProgram{key: key, row: matchableProgram{Name: title}, rules: tt.rules}
			matched, skipped := matchedOf([]decisionProgram{program}), map[programKey]*skippedProgram{}
			dropDuplicateTitles(now, matched, map[programKey]string{key: title}, tt.lastRecorded, skipped)

			if tt.want != nil {
				assert.Equal(t, map[programKey][]string{key: tt.want}, remainingRules(matched))
				assert.Empty(t, skipped)

				return
			}
			assert.Empty(t, matched)
			if assert.Contains(t, skipped, key) {
				assert.Equal(t, SkipReasonDuplicateTitle, skipped[key].reason)
				assert.Equal(t, tt.wantSkipped, ruleNames(skipped[key].rules))
				assert.Equal(t, tt.lastRecorded[historyKey{titleKey: title, serviceID: key.serviceID}], *skipped[key].lastRecorded)
			}

			// 理由を集めないとき (予約を作るとき) も、同じ番組を外す。
			matched = matchedOf([]decisionProgram{program})
			dropDuplicateTitles(now, matched, map[programKey]string{key: title}, tt.lastRecorded, nil)
			assert.Empty(t, matched)
		})
	}
}

// TestDropDuplicateTitlesOfSharedEvents は、同じイベントを流すほかのサービスで録画済みの番組も、録画済みとして外すことを確認する。
func TestDropDuplicateTitlesOfSharedEvents(t *testing.T) {
	t.Parallel()

	const (
		title = "こたつ特集"
		// mainService と subService は、同じイベントを流すサービス。otherService は、番組と関係のないサービス。
		mainService, subService, otherService = int64(100001), int64(100002), int64(100003)
	)
	now := slotBase()
	key := programKey{serviceID: subService, eventID: 10}
	recorded := func(ago map[int64]time.Duration) map[historyKey]time.Time {
		last := map[historyKey]time.Time{}
		for service, d := range ago {
			last[historyKey{titleKey: title, serviceID: service}] = now.Add(-d)
		}

		return last
	}
	const (
		shared = `[{"type":"shared","serviceId":1,"eventId":10},{"type":"shared","serviceId":2,"eventId":10}]`
		relay  = `[{"type":"relay","serviceId":1,"eventId":10}]`
	)
	tests := []struct {
		name         string
		relatedItems string
		rule         string
		lastRecorded map[historyKey]time.Time
		// want は、外した番組に添える、前に録った録画の終わりが、今よりどれだけ前か。nil なら外さない。
		want *time.Duration
	}{
		{name: "同じイベントを流すサービスで録画済み", relatedItems: shared, rule: ruleAvoid, lastRecorded: recorded(map[int64]time.Duration{mainService: time.Hour}), want: new(time.Hour)},
		{
			name: "両方で録画済みなら、後の録画を添える", relatedItems: shared, rule: ruleAvoid,
			lastRecorded: recorded(map[int64]time.Duration{mainService: time.Hour, subService: 2 * time.Hour}), want: new(time.Hour),
		},
		{
			name: "後の録画だけが期間の内", relatedItems: shared, rule: ruleAvoidWeek,
			lastRecorded: recorded(map[int64]time.Duration{mainService: 6 * day, subService: 8 * day}), want: new(6 * day),
		},
		{name: "期間より前", relatedItems: shared, rule: ruleAvoidWeek, lastRecorded: recorded(map[int64]time.Duration{mainService: 8 * day}), want: nil},
		{name: "関係のないサービスで録画済み", relatedItems: shared, rule: ruleAvoid, lastRecorded: recorded(map[int64]time.Duration{otherService: time.Hour}), want: nil},
		{name: "イベントを共有していない", relatedItems: `[]`, rule: ruleAvoid, lastRecorded: recorded(map[int64]time.Duration{mainService: time.Hour}), want: nil},
		{name: "イベントリレーは、同じイベントとみなさない", relatedItems: relay, rule: ruleAvoid, lastRecorded: recorded(map[int64]time.Duration{mainService: time.Hour}), want: nil},
		{name: "関連する番組を読めなければ、自分のサービスだけを見る", relatedItems: `{}`, rule: ruleAvoid, lastRecorded: recorded(map[int64]time.Duration{subService: time.Hour}), want: new(time.Hour)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			row := matchableProgram{Name: title, RelatedItems: []byte(tt.relatedItems)}
			matched := matchedOf([]decisionProgram{{key: key, row: row, rules: []string{tt.rule}}})
			skipped := map[programKey]*skippedProgram{}
			dropDuplicateTitles(now, matched, map[programKey]string{key: title}, tt.lastRecorded, skipped)

			if tt.want == nil {
				assert.Equal(t, map[programKey][]string{key: {tt.rule}}, remainingRules(matched))
				assert.Empty(t, skipped)

				return
			}
			assert.Empty(t, matched)
			if assert.Contains(t, skipped, key) {
				assert.Equal(t, now.Add(-*tt.want), *skipped[key].lastRecorded)
			}
		})
	}
}

// TestDropDuplicateTitlesChecksEveryProgram は、外さない番組や、ほかのルールが残る番組が混ざっていても、残りの番組も確認することを確認する。
// 番組を確認する順は毎回変わるので、途中で打ち切る誤りを見つけられるよう、番組を多くする。
func TestDropDuplicateTitlesChecksEveryProgram(t *testing.T) {
	t.Parallel()

	const count = 30
	now := slotBase()
	programs := []decisionProgram{}
	titleKeys, lastRecorded := map[programKey]string{}, map[historyKey]time.Time{}
	want := map[programKey][]string{}
	add := func(serviceID, eventID int64, recorded bool, rules, remaining []string) {
		key := programKey{serviceID: serviceID, eventID: eventID}
		title := fmt.Sprintf("番組 %d-%d", serviceID, eventID)
		programs = append(programs, decisionProgram{key: key, row: matchableProgram{Name: title}, rules: rules})
		titleKeys[key] = title
		if recorded {
			lastRecorded[historyKey{titleKey: title, serviceID: serviceID}] = now.Add(-time.Hour)
		}
		if remaining != nil {
			want[key] = remaining
		}
	}
	for i := range int64(count) {
		add(1, i, false, []string{ruleAvoid}, []string{ruleAvoid})
		add(2, i, true, []string{ruleAvoid, rulePlain}, []string{rulePlain})
		add(3, i, true, []string{ruleAvoid}, nil)
	}

	matched, skipped := matchedOf(programs), map[programKey]*skippedProgram{}
	dropDuplicateTitles(now, matched, titleKeys, lastRecorded, skipped)
	assert.Equal(t, want, remainingRules(matched))
	assert.Len(t, skipped, count)
}

// TestDropBundledBroadcasts は、同じエピソードをまとめて外した放送から、まとめるルールだけを外し、理由を分けて残すことを確認する (#1498)。
func TestDropBundledBroadcasts(t *testing.T) {
	t.Parallel()

	first, second := programKey{serviceID: 1, eventID: 10}, programKey{serviceID: 2, eventID: 20}
	// 同じエピソードだと確実に分かるよう、しょぼいカレンダーのエピソードで結びつける。
	episodeOf := func(count float64) *episode.Episode {
		return episode.Parse(&episode.Source{Name: "こたつ物語", Description: "", Extended: "", SeriesEpisode: nil, Anime: &episode.Anime{TID: 1, Count: count}})
	}
	broadcast := func(key programKey, hours int, count float64) *episode.Broadcast {
		start := slotBase().Add(time.Duration(hours) * time.Hour)

		return &episode.Broadcast{
			Episode: episodeOf(count), ServiceID: key.serviceID, EventID: key.eventID, StartAt: start, EndAt: start.Add(30 * time.Minute),
			Captioned: false, Satellite: false, Rejected: false,
		}
	}
	ref := &recordedEpisode{serviceID: 3, name: "録った回", endAt: slotBase().Add(-day), recordingID: nil}

	tests := []struct {
		name string
		// rules は、後の放送 second に一致したルール。先の放送 first には、同じエピソードをまとめるルールだけが一致する。
		rules []string
		// secondCount は、後の放送の話数。先の放送は第 1 話。recordedCount は、録画済みのエピソードの話数。0 なら録っていない。
		secondCount, recordedCount float64
		want                       map[programKey][]string
		wantSkipped, wantPartial   map[programKey]SkipReason
	}{
		{
			name: "違うエピソードは外さない", rules: []string{ruleBundle}, secondCount: 2,
			want: map[programKey][]string{first: {ruleBundle}, second: {ruleBundle}},
		},
		{
			name: "同じエピソードは 1 本だけを残す", rules: []string{ruleBundle}, secondCount: 1,
			want: map[programKey][]string{first: {ruleBundle}}, wantSkipped: map[programKey]SkipReason{second: SkipReasonOtherBroadcast},
		},
		{
			name: "まとめないルールも一致した放送は予約し、理由を別に残す", rules: []string{ruleBundle, rulePlain}, secondCount: 1,
			want: map[programKey][]string{first: {ruleBundle}, second: {rulePlain}}, wantPartial: map[programKey]SkipReason{second: SkipReasonOtherBroadcast},
		},
		{
			name: "録画済みのエピソードは、どの放送も外す", rules: []string{ruleBundle}, secondCount: 1, recordedCount: 1,
			want: map[programKey][]string{}, wantSkipped: map[programKey]SkipReason{first: SkipReasonRecordedEpisode, second: SkipReasonRecordedEpisode},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := func(skipped, partial map[programKey]*skippedProgram) map[programKey]*desiredProgram {
				matched := matchedOf([]decisionProgram{{key: first, rules: []string{ruleBundle}}, {key: second, rules: tt.rules}})
				recorded, refs := []*episode.Recorded{}, map[*episode.Recorded]*recordedEpisode{}
				if tt.recordedCount != 0 {
					r := &episode.Recorded{Episode: episodeOf(tt.recordedCount)}
					recorded, refs[r] = append(recorded, r), ref
				}
				dropBundledBroadcasts(matched, []*episode.Broadcast{broadcast(first, 1, 1), broadcast(second, 2, tt.secondCount)}, recorded, refs, skipped, partial)

				return matched
			}
			skipped, partial := map[programKey]*skippedProgram{}, map[programKey]*skippedProgram{}
			assert.Equal(t, tt.want, remainingRules(run(skipped, partial)))
			assertReasons(t, tt.wantSkipped, skipped)
			assertReasons(t, tt.wantPartial, partial)
			for _, all := range []map[programKey]*skippedProgram{skipped, partial} {
				for _, s := range all {
					assert.Equal(t, []string{ruleBundle}, ruleNames(s.rules))
					if s.reason == SkipReasonRecordedEpisode {
						assert.Same(t, ref, s.recorded)
						assert.Equal(t, ref.endAt, *s.lastRecorded)
					} else {
						assert.Equal(t, first, *s.instead)
					}
				}
			}

			assert.Equal(t, tt.want, remainingRules(run(nil, map[programKey]*skippedProgram{})), "the same programs are dropped without collecting the reasons")
		})
	}
}

// TestDropEarlierEpisodes は、録画済みのエピソードか予約したエピソードより前のエピソードの放送から、前のエピソードを録らないルールだけを外すことを確認する (#1499)。
func TestDropEarlierEpisodes(t *testing.T) {
	t.Parallel()

	key := programKey{serviceID: 1, eventID: 10}
	aired := func(name string, hours int) *episode.Aired {
		return airedOf(name, "", nil, slotBase().Add(time.Duration(hours)*time.Hour))
	}
	target := aired("こたつ物語 第3話", 0)
	bundled := func() map[programKey]*skippedProgram {
		return map[programKey]*skippedProgram{key: {rules: []*compiledRule{decisionRules()[ruleBundle]}, reason: SkipReasonOtherBroadcast}}
	}
	tests := []struct {
		name     string
		rules    []string
		opponent *episode.Aired
		// bundled は、同じエピソードをまとめたときに、一部のルールを外した理由。
		bundled map[programKey]*skippedProgram
		want    map[programKey][]string
		// wantReason は、予約しなかった理由。空なら予約する。wantRules は、そのときに外したルール。
		wantReason SkipReason
		wantRules  []string
		wantLater  int
	}{
		{name: "前に後のエピソードを録った", rules: []string{ruleEarlier}, opponent: aired("こたつ物語 第5話", -1), wantReason: SkipReasonEarlierEpisode, wantRules: []string{ruleEarlier}, wantLater: 5},
		{name: "前に録ったのが前のエピソード", rules: []string{ruleEarlier}, opponent: aired("こたつ物語 第2話", -1), want: map[programKey][]string{key: {ruleEarlier}}},
		{name: "後のエピソードの放送が、この放送より後", rules: []string{ruleEarlier}, opponent: aired("こたつ物語 第5話", 1), want: map[programKey][]string{key: {ruleEarlier}}},
		{name: "別のシリーズ", rules: []string{ruleEarlier}, opponent: aired("みかん物語 第5話", -1), want: map[programKey][]string{key: {ruleEarlier}}},
		{name: "ほかのルールが残れば予約する", rules: []string{ruleEarlier, rulePlain}, opponent: aired("こたつ物語 第5話", -1), want: map[programKey][]string{key: {rulePlain}}},
		{
			name: "まとめた理由があれば、それを優先し、外したルールを足す", rules: []string{ruleEarlier}, opponent: aired("こたつ物語 第5話", -1), bundled: bundled(),
			wantReason: SkipReasonOtherBroadcast, wantRules: []string{ruleBundle, ruleEarlier},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			run := func(skipped map[programKey]*skippedProgram) map[programKey]*desiredProgram {
				matched := matchedOf([]decisionProgram{{key: key, rules: tt.rules}})
				opponents := map[string][]*episode.Aired{tt.opponent.Episode.Series: {tt.opponent}}
				dropEarlierEpisodes(matched, map[programKey]*episode.Aired{key: target}, opponents, skipped, tt.bundled)

				return matched
			}
			skipped := map[programKey]*skippedProgram{}
			matched := run(skipped)
			if tt.wantReason == "" {
				assert.Equal(t, tt.want, remainingRules(matched))
				assert.Empty(t, skipped)

				return
			}
			assert.Empty(t, matched)
			if assert.Contains(t, skipped, key) {
				assert.Equal(t, tt.wantReason, skipped[key].reason)
				assert.Equal(t, tt.wantRules, ruleNames(skipped[key].rules))
				assert.Equal(t, tt.wantLater, skipped[key].laterEpisode)
			}
			assert.Empty(t, run(nil), "the program is dropped without collecting the reasons")
		})
	}
}

// assertReasons は、番組ごとの外した理由が want と同じことを確認する。
func assertReasons(t *testing.T, want map[programKey]SkipReason, got map[programKey]*skippedProgram) {
	t.Helper()

	reasons := map[programKey]SkipReason{}
	for key, s := range got {
		reasons[key] = s.reason
	}
	if want == nil {
		want = map[programKey]SkipReason{}
	}
	assert.Equal(t, want, reasons)
}

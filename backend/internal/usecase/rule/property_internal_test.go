package rule

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"pgregory.net/rapid"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/domain/match"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
)

// slotBase は、番組の枠を作る基準の時刻。
func slotBase() time.Time {
	return time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC)
}

// drawSlot は、slotBase から 1 時間の内に始まる、1 時間までの枠を、分の単位で作る。
func drawSlot(t *rapid.T, label string) broadcastSlot {
	start := slotBase().Add(time.Duration(rapid.IntRange(0, 60).Draw(t, label+"Start")) * time.Minute)

	return broadcastSlot{startAt: start, endAt: start.Add(time.Duration(rapid.IntRange(1, 60).Draw(t, label+"Minutes")) * time.Minute)}
}

func toJSON(t *rapid.T, v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("failed to encode %+v: %v", v, err)
	}

	return b
}

// propertyRule は、番組名のどれかのキーワードに一致する番組を予約するルールを作る。
func propertyRule(t *rapid.T, n int, keywords ...string) *compiledRule {
	c := &match.Conditions{KeywordMatch: match.KeywordMatchAny}
	for _, text := range keywords {
		c.Keywords = append(c.Keywords, &match.Keyword{Text: text, Fields: []match.Field{match.FieldName}})
	}
	matcher, err := match.Compile(c, time.UTC)
	if err != nil {
		t.Fatalf("failed to compile %+v: %v", c, err)
	}

	return &compiledRule{Rule: &Rule{ID: uuid.MustParse(fmt.Sprintf("00000000-0000-0000-0000-%012d", n)), Conditions: c}, matcher: matcher}
}

// sharedGroups は、同じイベントを流している番組の組の数。
const sharedGroups = 3

// drawSharedGroups は、番組を組に分ける。同じ組の番組は、同じイベントを流していることにする。
func drawSharedGroups(t *rapid.T) [sharedGroups][]programKey {
	groups := [sharedGroups][]programKey{}
	for i := range rapid.IntRange(1, 8).Draw(t, "programs") {
		group := rapid.IntRange(0, sharedGroups-1).Draw(t, "group")
		groups[group] = append(groups[group], programKey{
			serviceID: int64(rapid.IntRange(1, 2).Draw(t, "network"))*serviceIDBase + int64(rapid.IntRange(1, 9).Draw(t, "service")),
			eventID:   int64(i + 1),
		})
	}

	return groups
}

// drawRelatedItem は、番組 key が、番組 other を種類 relation の関連に挙げる項目を作る。
// 同じネットワークの番組なら、ネットワーク ID を省くことがある。
func drawRelatedItem(t *rapid.T, relation string, key, other programKey) *domain.RelatedItem {
	network := other.serviceID / serviceIDBase
	item := &domain.RelatedItem{
		Type: relation, NetworkID: int(network), ServiceID: int(other.serviceID % serviceIDBase), EventID: int(other.eventID),
	}
	if network == key.serviceID/serviceIDBase && rapid.Bool().Draw(t, "omitNetwork") {
		item.NetworkID = 0
	}

	return item
}

// TestPickSharedEventsProperty は、互いを関連に挙げる番組 (イベント共有) のうち一致したものから、どの組でも、
// サービス ID の最も小さい 1 つだけが残ることを確認する (設計書 4.4)。イベント共有でない関連では絞らない。
func TestPickSharedEventsProperty(t *testing.T) {
	t.Parallel()

	rapid.Check(t, func(t *rapid.T) {
		groups := drawSharedGroups(t)
		matched := map[programKey][]byte{}
		want := map[programKey]bool{}
		for i, members := range groups {
			remaining := slices.DeleteFunc(slices.Clone(members), func(programKey) bool { return rapid.Bool().Draw(t, "unmatched") })
			if len(remaining) > 0 {
				want[slices.MinFunc(remaining, compareKeys)] = true
			}
			for _, key := range remaining {
				related := []*domain.RelatedItem{}
				for _, other := range members {
					if other != key {
						related = append(related, drawRelatedItem(t, relatedShared, key, other))
					}
				}
				// ほかの組の番組とは、イベント共有でない関係 (リレー) で結ぶ。
				for _, other := range groups[(i+1)%sharedGroups] {
					related = append(related, drawRelatedItem(t, "relay", key, other))
				}
				matched[key] = toJSON(t, related)
			}
		}

		pickSharedEvents(matched, func(related []byte) []byte { return related })
		got := map[programKey]bool{}
		for key := range matched {
			got[key] = true
		}
		if !maps.Equal(got, want) {
			t.Fatalf("groups %v: got %v, want %v", groups, got, want)
		}
	})
}

// TestBroadcastSlotProperty は、同じ枠かどうかと、枠に収まるかどうかの判定が、1 分ごとに数えた結果と同じになることを確認する
// (設計書 4.3、#1875、#1903)。同じ枠とみなすのは、重なりが短い方の長さの半分を超えるときだけである。
func TestBroadcastSlotProperty(t *testing.T) {
	t.Parallel()

	minutes := func(s broadcastSlot) []time.Time {
		list := []time.Time{}
		for at := s.startAt; at.Before(s.endAt); at = at.Add(time.Minute) {
			list = append(list, at)
		}

		return list
	}
	rapid.Check(t, func(t *rapid.T) {
		a, b := drawSlot(t, "a"), drawSlot(t, "b")
		shared := 0
		for _, at := range minutes(a) {
			if slices.ContainsFunc(minutes(b), at.Equal) {
				shared++
			}
		}

		want := 2*shared > min(len(minutes(a)), len(minutes(b)))
		if a.overlaps(b) != want || b.overlaps(a) != want {
			t.Fatalf("%v and %v share %d minutes: got %t and %t, want %t", a, b, shared, a.overlaps(b), b.overlaps(a), want)
		}
		if got, want := a.contains(b), shared == len(minutes(b)); got != want {
			t.Fatalf("%v contains %v: got %t, want %t", a, b, got, want)
		}
	})
}

// drawPeriodRule は、番組名に keyword を含む番組に一致し、有効期間を持つことがあるルールを作る。
// 有効期間の境界は、番組の開始と同じ範囲から選び、開始にちょうど当たることもあるようにする。
func drawPeriodRule(t *rapid.T, n int, keyword string) *compiledRule {
	r := propertyRule(t, n, keyword)
	if rapid.Bool().Draw(t, "hasValidFrom") {
		r.ValidFrom = new(drawSlot(t, "validFrom").startAt)
	}
	if rapid.Bool().Draw(t, "hasValidUntil") {
		r.ValidUntil = new(drawSlot(t, "validUntil").startAt)
	}

	return r
}

// matchedRuleIDs は、番組の eventId ごとに、matchPrograms で一致したルールの ID を、一致した順に返す。
func matchedRuleIDs(t *rapid.T, rows []matchableProgram, rules []*compiledRule) map[int64][]uuid.UUID {
	matched, _, err := matchPrograms(rows, rules, []*compiledWatchRule{})
	if err != nil {
		t.Fatalf("failed to match the programs: %v", err)
	}
	ids := map[int64][]uuid.UUID{}
	for key, d := range matched {
		for _, r := range d.rules {
			ids[key.eventID] = append(ids[key.eventID], r.ID)
		}
	}

	return ids
}

// TestMatchProgramsProperty は、番組をまとめて並べて照合した結果が、番組とルールを 1 つずつ照合した結果を集めたものと
// 同じになることを確認する (設計書 4.3、#878)。ほかの番組やルールの有無で、一致するルールは変わらない。
func TestMatchProgramsProperty(t *testing.T) {
	t.Parallel()

	words := []string{"猫", "島", "旅", "夜"}
	rapid.Check(t, func(t *rapid.T) {
		rules := make([]*compiledRule, rapid.IntRange(0, 4).Draw(t, "rules"))
		for i := range rules {
			rules[i] = drawPeriodRule(t, i, rapid.SampledFrom(words).Draw(t, "keyword"))
		}
		rows := make([]matchableProgram, rapid.IntRange(0, 40).Draw(t, "programs"))
		for i := range rows {
			slot := drawSlot(t, "program")
			name := strings.Join(rapid.SliceOfN(rapid.SampledFrom(words), 0, 3).Draw(t, "name"), "")
			rows[i] = matchableProgram{
				ServiceID: serviceIDBase + 1, EventID: int64(i), StartAt: slot.startAt, EndAt: slot.endAt, Name: name, NameNormalized: name,
				ExtendedNormalized: new(""), Genres: []byte("[]"), RelatedItems: []byte("[]"),
			}
		}

		want := map[int64][]uuid.UUID{}
		for _, row := range rows {
			for _, r := range rules {
				for eventID, ids := range matchedRuleIDs(t, []matchableProgram{row}, []*compiledRule{r}) {
					want[eventID] = append(want[eventID], ids...)
				}
			}
		}
		if got := matchedRuleIDs(t, rows, rules); !maps.EqualFunc(got, want, slices.Equal) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})
}

// unmatchedReservation は、どのルールにも一致しなくなったルール予約と、それを残すかどうかを決める状態。
type unmatchedReservation struct {
	row *sqlc.ListFutureProgramReservationsRow
	// matching は、予約に残した番組に一致するルールに結び付いているかどうか。
	matching bool
	// skipped は、照合から外したルールに結び付いているかどうか。
	skipped bool
	// linked は、結び付いたルールの ID。
	linked map[uuid.UUID]bool
	// replaced は、同じ枠に、ルールに一致する別のイベントの番組があるかどうか。
	replaced bool
	keep     *keepPolicy
	result   *Result
}

// drawUnmatchedReservation は、どのルールにも一致しなくなったルール予約を作る。
func drawUnmatchedReservation(t *rapid.T) *unmatchedReservation {
	slot := drawSlot(t, "reservation")
	row := &sqlc.ListFutureProgramReservationsRow{
		Kind: domain.ReservationKindRule, ServiceID: serviceIDBase + 1, EventID: new(int64(1)), StartAt: slot.startAt, EndAt: slot.endAt,
		Enabled: rapid.Bool().Draw(t, "enabled"), Name: "猫の島", Extended: []byte("{}"), Genres: []byte("[]"),
		// 録画が始まった予約は少なめにする。多いと、ほかの決まりを確認する組み合わせが減る。
		Recording: rapid.IntRange(0, 4).Draw(t, "recording") == 4,
		Listed:    rapid.Bool().Draw(t, "listed"),
	}
	// EPG から消えた番組は、終了時刻も決まっていないものとして読む。
	row.Decided = row.Listed && rapid.Bool().Draw(t, "decided")

	// ルールは、予約に残した番組に一致するもの、書き換えて一致しなくなったもの、照合から外したもの、消したものの 4 つ。
	matching, changed, skipped, deleted := propertyRule(t, 1, "猫"), propertyRule(t, 2, "犬"), propertyRule(t, 3, "猫"), propertyRule(t, 4, "猫")
	linked := map[uuid.UUID]bool{}
	for _, r := range []*compiledRule{matching, changed, skipped, deleted} {
		if rapid.Bool().Draw(t, "linked") {
			linked[r.ID] = true
		}
	}
	result := newResult()
	result.Skipped[skipped.ID] = errors.New("unreadable")

	matched := map[programKey]*desiredProgram{}
	other := drawSlot(t, "other")
	hasOther := rapid.Bool().Draw(t, "hasOther")
	if hasOther {
		matched[programKey{serviceID: row.ServiceID, eventID: 2}] = &desiredProgram{
			row: matchableProgram{StartAt: other.startAt, EndAt: other.endAt}, rules: []*compiledRule{matching},
		}
	}

	return &unmatchedReservation{
		row: row, matching: linked[matching.ID], skipped: linked[skipped.ID], linked: linked, replaced: hasOther && slot.overlaps(other),
		keep: newKeepPolicy([]*compiledRule{matching, changed}, matched), result: result,
	}
}

// keptAnyway は、ほかの状態によらず残す予約かどうかを返す。録画が始まった予約 (#304) と、照合から外したルールの予約 (#529)。
func (r *unmatchedReservation) keptAnyway() bool {
	return r.row.Recording || r.skipped
}

// TestKeepsUnmatchedProperty は、どのルールにも一致しなくなったルール予約を残すかどうかが、設計書 4.3 の決まりを、
// 予約の状態のどんな組み合わせでも守ることを確認する。
func TestKeepsUnmatchedProperty(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// applies は、決まりが当たる予約かどうかを返す。
		applies func(r *unmatchedReservation) bool
		want    bool
	}{
		{name: "recording reservation or reservation of a skipped rule", want: true, applies: (*unmatchedReservation).keptAnyway},
		{name: "disabled reservation with a rule", want: true, applies: func(r *unmatchedReservation) bool {
			return !r.row.Enabled && len(r.linked) > 0
		}},
		{name: "reservation without rules", want: false, applies: func(r *unmatchedReservation) bool {
			return !r.row.Recording && len(r.linked) == 0
		}},
		{name: "program in the EPG", want: false, applies: func(r *unmatchedReservation) bool {
			return !r.keptAnyway() && r.row.Enabled && r.row.Decided
		}},
		{name: "end became undecided", want: true, applies: func(r *unmatchedReservation) bool {
			return r.row.Listed && !r.row.Decided && len(r.linked) > 0
		}},
		{name: "replaced by another event", want: false, applies: func(r *unmatchedReservation) bool {
			return !r.keptAnyway() && r.row.Enabled && !r.row.Listed && r.replaced
		}},
		{name: "vanished program that a linked rule still matches", want: true, applies: func(r *unmatchedReservation) bool {
			return !r.row.Listed && !r.replaced && r.matching
		}},
		{name: "vanished program that no linked rule matches", want: false, applies: func(r *unmatchedReservation) bool {
			return !r.keptAnyway() && r.row.Enabled && !r.row.Listed && !r.matching
		}},
	}
	rapid.Check(t, func(t *rapid.T) {
		r := drawUnmatchedReservation(t)
		kept, err := keepsUnmatched(r.row, r.linked, r.keep, r.result)
		if err != nil {
			t.Fatalf("failed to decide: %v", err)
		}
		for _, tt := range tests {
			if tt.applies(r) && kept != tt.want {
				t.Fatalf("%s: got %t, want %t for %+v", tt.name, kept, tt.want, r.row)
			}
		}
	})
}

// TestTitleKeyProperty は、番組名に放送の種類のマークを付けても、全角で書いても、重複の回避のキーが変わらず、
// 話数が違えばキーも違うことを確認する (設計書 4.4)。
func TestTitleKeyProperty(t *testing.T) {
	t.Parallel()

	rapid.Check(t, func(t *rapid.T) {
		words := rapid.SliceOfN(rapid.SampledFrom([]string{"猫", "島の夜", "SEASON", "Cat", "[前]", "[劇場版]", "新世界"}), 1, 4).Draw(t, "words")
		episode := rapid.IntRange(1, 200).Draw(t, "episode")
		plain := fmt.Sprintf("%s #%d", strings.Join(words, " "), episode)

		// 語の間の空白を、マークか全角の空白に替える。
		var marked strings.Builder
		for word := range strings.FieldsSeq(plain) {
			marks := rapid.SliceOfN(rapid.SampledFrom([]string{"🈟", "🈑", "⚿", "[新]", "【再】", "(字)", "[HDR]", "（他）", "　"}), 1, 2).Draw(t, "marks")
			marked.WriteString(strings.Join(marks, "") + strings.ReplaceAll(word, "SEASON", "ＳＥＡＳＯＮ"))
		}
		if got, want := TitleKey(marked.String()), TitleKey(plain); got != want {
			t.Fatalf("%q: got %q, want the key of %q, %q", marked.String(), got, plain, want)
		}

		next := fmt.Sprintf("%s #%d", strings.Join(words, " "), episode+1)
		if TitleKey(next) == TitleKey(plain) {
			t.Fatalf("%q and %q have the same key", next, plain)
		}
	})
}

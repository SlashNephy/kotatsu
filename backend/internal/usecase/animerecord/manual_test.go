package animerecord_test

import (
	"net/http"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/usecase/animerecord"
)

// TestRecordManually は、手で選んだエピソードの記録を、番組、録画、作品の 1 話のどれからも作り、同じエピソードを二重に記録しないことを確認する (#1232)。
func TestRecordManually(t *testing.T) {
	t.Parallel()

	program := &animerecord.ManualTarget{
		Program: &animerecord.ManualProgram{ServiceID: serviceID(), StartAt: at(12, 0), Name: titleA}, RecordingID: nil, Work: nil,
	}
	work := func(number float64) *animerecord.ManualTarget {
		return &animerecord.ManualTarget{Program: nil, RecordingID: nil, Work: &animerecord.ManualWork{TID: testTID, Number: number, Title: titleA}}
	}
	tests := []struct {
		name string
		// targets は、順に記録を頼むもの。wantErrs は、それぞれの結果 (nil なら成功)。
		targets  []*animerecord.ManualTarget
		wantErrs []error
		want     []string
		wantJobs int
	}{
		{
			name: "番組に結びついたエピソードをすべて記録し、二度は記録しない", targets: []*animerecord.ManualTarget{program, program},
			wantErrs: []error{nil, animerecord.ErrAlreadyRecorded}, want: []string{annictThirdPending, annictFourthPending}, wantJobs: 1,
		},
		{
			name: "作品のエピソードを記録し、同じエピソードは二度記録しない", targets: []*animerecord.ManualTarget{work(5), work(5), work(6)},
			wantErrs: []error{nil, animerecord.ErrAlreadyRecorded, nil}, want: []string{"annict:5:pending", "annict:6:pending"}, wantJobs: 2,
		},
		{
			name: "作品のエピソードを手で記録したら、そのエピソードの番組を見ても記録しない", targets: []*animerecord.ManualTarget{work(3), program},
			// 番組の第 4 話だけを記録する。
			wantErrs: []error{nil, nil}, want: []string{annictThirdPending, annictFourthPending}, wantJobs: 2,
		},
		{
			name: "番組で記録したエピソードは、作品のエピソードとしても記録しない", targets: []*animerecord.ManualTarget{program, work(4)},
			wantErrs: []error{nil, animerecord.ErrAlreadyRecorded}, want: []string{annictThirdPending, annictFourthPending}, wantJobs: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newRecordFixture(t)
			f.connect(t, f.alice, animerecord.DestinationAnnict)
			for i, target := range tt.targets {
				err := f.service.RecordManually(t.Context(), f.pool, f.inserter, f.alice.UserID, target)
				if tt.wantErrs[i] == nil {
					require.NoError(t, err, i)
				} else {
					require.ErrorIs(t, err, tt.wantErrs[i], i)
				}
			}
			assert.Equal(t, tt.want, pendingRecords(t, f, f.alice.UserID))
			assert.Len(t, f.inserter.taken(), tt.wantJobs)
		})
	}
}

// TestRecordManuallyRejects は、連携が無効なとき、連携していないとき、記録できるエピソードがないときに、記録を作らないことを確認する。
func TestRecordManuallyRejects(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		prepare func(t *testing.T, f *recordFixture)
		target  *animerecord.ManualTarget
		wantErr error
	}{
		{
			name: "連携していない", prepare: func(*testing.T, *recordFixture) {},
			target:  &animerecord.ManualTarget{Program: nil, RecordingID: nil, Work: &animerecord.ManualWork{TID: testTID, Number: 1, Title: ""}},
			wantErr: animerecord.ErrNotConnected,
		},
		{
			name: "エピソードに結びついていない番組", prepare: func(t *testing.T, f *recordFixture) {
				t.Helper()
				f.connect(t, f.alice, animerecord.DestinationAnnict)
			},
			target: &animerecord.ManualTarget{
				Program: &animerecord.ManualProgram{ServiceID: serviceID(), StartAt: at(11, 0), Name: "ニュース"}, RecordingID: nil, Work: nil,
			},
			wantErr: animerecord.ErrNothingToRecord,
		},
		{
			name: "連携が無効", prepare: func(t *testing.T, f *recordFixture) {
				t.Helper()
				f.connect(t, f.alice, animerecord.DestinationAnnict)
				setLinking(t, f, false)
			},
			target:  &animerecord.ManualTarget{Program: nil, RecordingID: nil, Work: &animerecord.ManualWork{TID: testTID, Number: 1, Title: ""}},
			wantErr: animerecord.ErrUnavailable,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newRecordFixture(t)
			tt.prepare(t, f)
			require.ErrorIs(t, f.service.RecordManually(t.Context(), f.pool, f.inserter, f.alice.UserID, tt.target), tt.wantErr)
			assert.Empty(t, pendingRecords(t, f, f.alice.UserID))
		})
	}
}

// TestRecordManuallySends は、作品のエピソードを手で記録したら、プレイヤーで見たときと同じジョブで記録先に送ることを確認する (#1232)。
func TestRecordManuallySends(t *testing.T) {
	t.Parallel()
	f := newRecordFixture(t)
	f.connect(t, f.alice, animerecord.DestinationAnnict)
	target := &animerecord.ManualTarget{Program: nil, RecordingID: nil, Work: &animerecord.ManualWork{TID: testTID, Number: 3, Title: titleA}}
	require.NoError(t, f.service.RecordManually(t.Context(), f.pool, f.inserter, f.alice.UserID, target))
	jobs := f.inserter.taken()
	require.Len(t, jobs, 1)
	assert.Equal(t, int64(0), jobs[0].ServiceID, "a manual record is not tied to a program")

	require.NoError(t, f.service.Record(t.Context(), f.pool, &jobs[0], false))
	records, _, _ := f.annict.snapshot()
	assert.Equal(t, []string{"E3"}, records)
	assert.Equal(t, []string{annictThirdRecorded}, pendingRecords(t, f, f.alice.UserID))
}

// statusWatched は、作品 (annictWorkID) を「見た」にした記録。
const statusWatched = "W10:WATCHED"

// keepOnlyRecordingEpisodes は、12:00 からの番組の結びつきを録画にコピーし、番組の結びつきを消す。古い番組を消した後を再現する。
func keepOnlyRecordingEpisodes(t *testing.T, f *recordFixture) {
	t.Helper()
	recordingID := uuid.New()
	_, err := f.pool.Exec(t.Context(), `INSERT INTO recordings (id, service_id, name, description, start_at, end_at, state, recorded_from, created_at, updated_at)
		VALUES ($1, $2, 'テスト', '', $3, $4, 'completed', $3, now(), now())`, recordingID, serviceID(), at(12, 0), at(12, 30))
	require.NoError(t, err)
	for _, statement := range []string{
		`INSERT INTO recording_anime_matches (recording_id, matched_at) VALUES ($1, now())`,
		`INSERT INTO recording_anime_episodes (recording_id, position, source, syobocal_tid, count_start, count_end, is_first, is_last)
			SELECT $1, position, source, syobocal_tid, count_start, count_end, is_first, is_last FROM program_anime_episodes`,
	} {
		_, err := f.pool.Exec(t.Context(), statement, recordingID)
		require.NoError(t, err)
	}
	_, err = f.pool.Exec(t.Context(), `DELETE FROM program_anime_episodes`)
	require.NoError(t, err)
}

// TestRecordManuallyWorkStatus は、作品のエピソードを番組によらず手で記録したときも、放送の第 1 話と最終話のマークのとおりに
// 作品の状態を変えることを確認する (#3354)。
func TestRecordManuallyWorkStatus(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// first と last は、第 3 話と第 4 話の 2 話連続の放送に付けるマーク。
		first, last bool
		// recordingOnly は、番組の結びつきを消し、録画の結びつきだけを残すかどうか。
		recordingOnly bool
		number        float64
		want          []string
	}{
		{name: "最終話なら見たにする", first: false, last: true, recordingOnly: false, number: 4, want: []string{statusWatched}},
		{name: "録画の結びつきだけが残っていても、最終話なら見たにする", first: false, last: true, recordingOnly: true, number: 4, want: []string{statusWatched}},
		{name: "最終話を含む放送の、最終話より前の話数では変えない", first: false, last: true, recordingOnly: false, number: 3, want: []string{}},
		{name: "第1話なら見てるにする", first: true, last: false, recordingOnly: false, number: 3, want: []string{"W10:WATCHING"}},
		{name: "第1話を含む放送の、第1話より後の話数では変えない", first: true, last: false, recordingOnly: false, number: 4, want: []string{}},
		{name: "マークがなければ変えない", first: false, last: false, recordingOnly: false, number: 4, want: []string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newRecordFixture(t)
			f.connect(t, f.alice, animerecord.DestinationAnnict)
			_, err := f.service.SaveSettings(t.Context(), f.pool, f.alice.UserID, &animerecord.UserSettings{
				ThresholdPercent: animerecord.DefaultThresholdPercent,
				Rules:            &animerecord.StatusRules{WatchingOnFirst: true, WatchingOnEpisode: false, WatchedOnLast: true},
			})
			require.NoError(t, err)
			_, err = f.pool.Exec(t.Context(), `UPDATE program_anime_episodes SET is_first = $1, is_last = $2 WHERE syobocal_tid = $3`, tt.first, tt.last, testTID)
			require.NoError(t, err)
			if tt.recordingOnly {
				keepOnlyRecordingEpisodes(t, f)
			}

			target := &animerecord.ManualTarget{Program: nil, RecordingID: nil, Work: &animerecord.ManualWork{TID: testTID, Number: tt.number, Title: titleA}}
			_, err = f.service.RecordManuallyNow(t.Context(), f.pool, f.inserter, f.alice.UserID, target)
			require.NoError(t, err)
			_, statuses, _ := f.annict.snapshot()
			assert.Equal(t, tt.want, statuses)
		})
	}
}

// TestRecordManuallyConcurrently は、同じ作品のエピソードを同時に記録しても、1 回だけ記録することを確認する (#1232)。
func TestRecordManuallyConcurrently(t *testing.T) {
	t.Parallel()
	f := newRecordFixture(t)
	f.connect(t, f.alice, animerecord.DestinationAnnict)
	target := &animerecord.ManualTarget{Program: nil, RecordingID: nil, Work: &animerecord.ManualWork{TID: testTID, Number: 7, Title: titleA}}
	const n = 5
	errs := make(chan error, n)
	start := make(chan struct{})
	for range n {
		go func() {
			<-start
			// 頼んだ日時が重ならないよう、時計を進めてから頼む。
			f.clock.Advance(time.Millisecond)
			errs <- f.service.RecordManually(t.Context(), f.pool, f.inserter, f.alice.UserID, target)
		}()
	}
	close(start)
	succeeded := 0
	for range n {
		if err := <-errs; err == nil {
			succeeded++
		} else {
			require.ErrorIs(t, err, animerecord.ErrAlreadyRecorded)
		}
	}
	assert.Equal(t, 1, succeeded)
	assert.Equal(t, []string{"annict:7:pending"}, pendingRecords(t, f, f.alice.UserID))
}

// TestRecordManuallyRecording は、録画から、録画にコピーした結びつきのエピソードを記録することを確認する (#1232)。
func TestRecordManuallyRecording(t *testing.T) {
	t.Parallel()
	f := newRecordFixture(t)
	f.connect(t, f.alice, animerecord.DestinationAnnict)
	recordingID := uuid.MustParse("0192f000-0000-7000-8000-000000000001")
	_, err := f.pool.Exec(t.Context(), `INSERT INTO recordings (id, service_id, name, description, start_at, end_at, state, recorded_from, created_at, updated_at)
		VALUES ($1, $2, 'テスト', '', $3, $4, 'completed', $3, now(), now())`, recordingID, serviceID(), at(12, 0), at(12, 30))
	require.NoError(t, err)
	_, err = f.pool.Exec(t.Context(), `INSERT INTO recording_anime_matches (recording_id, matched_at) VALUES ($1, now())`, recordingID)
	require.NoError(t, err)
	_, err = f.pool.Exec(t.Context(), `INSERT INTO recording_anime_episodes (recording_id, position, source, syobocal_tid, count_start, count_end, is_first, is_last)
		VALUES ($1, 0, 'syobocal', 6776, 3, 3, false, false)`, recordingID)
	require.NoError(t, err)

	target := &animerecord.ManualTarget{Program: nil, RecordingID: &recordingID, Work: nil}
	require.NoError(t, f.service.RecordManually(t.Context(), f.pool, f.inserter, f.alice.UserID, target))
	assert.Equal(t, []string{annictThirdPending}, pendingRecords(t, f, f.alice.UserID))
}

// TestRecordManuallyNow は、手で記録したエピソードを、その場で記録先に送って結果を返すことを確認する (#2920)。
// 送れなかったときに送り直すジョブは、その場で送る間に動かないよう、遅らせて入れる。結果は画面に返すので、通知しない。
func TestRecordManuallyNow(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// prepare は、頼む前に記録先や Inserter に起こすこと。
		prepare func(f *recordFixture)
		want    animerecord.ManualDestinationResult
		// wantRecords は、頼んだ後の記録の行。wantSent は、Annict に送った記録。
		wantRecords []string
		wantSent    []string
	}{
		{
			name:        "recorded",
			want:        animerecord.ManualDestinationResult{Destination: animerecord.DestinationAnnict, Recorded: 1, Failed: 0, Queued: 0},
			wantRecords: []string{annictThirdRecorded},
			wantSent:    []string{"E3"},
		},
		{
			name: "not on Annict",
			prepare: func(f *recordFixture) {
				f.annict.works[annictWorkID].Episodes = []fakeEpisode{{ID: "E4", AnnictID: 104, Number: new(4)}}
			},
			want:        animerecord.ManualDestinationResult{Destination: animerecord.DestinationAnnict, Recorded: 0, Failed: 1, Queued: 0},
			wantRecords: []string{annictThirdFailed},
			wantSent:    []string{},
		},
		{
			// 記録先の 5xx は、行を pending のまま残し、遅らせたジョブに送り直させる。
			name:        "temporary failure",
			prepare:     func(f *recordFixture) { f.annict.failNext(opCreateRecord, http.StatusInternalServerError, 1) },
			want:        animerecord.ManualDestinationResult{Destination: animerecord.DestinationAnnict, Recorded: 0, Failed: 0, Queued: 1},
			wantRecords: []string{annictThirdPending},
			wantSent:    []string{},
		},
		{
			// 同じ番組と記録先のジョブが既にあれば、そのジョブが送るので、その場では送らない。
			name:        "job already queued",
			prepare:     func(f *recordFixture) { f.inserter.duplicate = true },
			want:        animerecord.ManualDestinationResult{Destination: animerecord.DestinationAnnict, Recorded: 0, Failed: 0, Queued: 1},
			wantRecords: []string{annictThirdPending},
			wantSent:    []string{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newRecordFixture(t)
			f.connect(t, f.alice, animerecord.DestinationAnnict)
			if tt.prepare != nil {
				tt.prepare(f)
			}
			target := &animerecord.ManualTarget{Program: nil, RecordingID: nil, Work: &animerecord.ManualWork{TID: testTID, Number: 3, Title: titleA}}
			result, err := f.service.RecordManuallyNow(t.Context(), f.pool, f.inserter, f.alice.UserID, target)
			require.NoError(t, err)
			require.Len(t, result.Destinations, 1)
			got := *result.Destinations[0]
			got.URL, got.Reason = "", ""
			assert.Equal(t, tt.want, got)
			if tt.want.Failed > 0 {
				assert.Contains(t, result.Destinations[0].Reason, "not on Annict")
			}
			assert.Equal(t, tt.wantRecords, pendingRecords(t, f, f.alice.UserID))
			records, _, _ := f.annict.snapshot()
			assert.Equal(t, tt.wantSent, nonNilStrings(records))
			assert.Zero(t, notificationCount(t, f), "the result is shown on the screen, so it is not notified")

			f.inserter.mu.Lock()
			defer f.inserter.mu.Unlock()
			if f.inserter.duplicate {
				assert.Empty(t, f.inserter.scheduled)

				return
			}
			require.Len(t, f.inserter.scheduled, 1)
			assert.True(t, f.inserter.scheduled[0].After(f.clock.Now().Add(time.Minute)),
				"the job starts after the request has stopped sending, so that the same episode is not sent twice")
		})
	}
}

// noonProgramTarget は、第 3 話と第 4 話を結びつけた 12:00 からの番組を、手で記録する対象にして返す。
func noonProgramTarget() *animerecord.ManualTarget {
	return &animerecord.ManualTarget{
		Program: &animerecord.ManualProgram{ServiceID: serviceID(), StartAt: at(12, 0), Name: "テスト"}, RecordingID: nil, Work: nil,
	}
}

// TestRecordManuallyNowRetriesFailed は、記録できなかったエピソードを手で記録し直すと、もう一度送ることを確認する (#2920)。
// 送り直すエピソードがなければ、遅らせて入れたジョブを消すので、続けて記録し直しても、残ったジョブに止められない。
func TestRecordManuallyNowRetriesFailed(t *testing.T) {
	t.Parallel()
	f := newRecordFixture(t)
	f.connect(t, f.alice, animerecord.DestinationAnnict)
	f.inserter.unique = true
	program := noonProgramTarget()
	// Annict に第 3 話がまだなく、記録できない。後から第 3 話が足される。
	episodes := f.annict.works[annictWorkID].Episodes
	f.annict.works[annictWorkID].Episodes = []fakeEpisode{{ID: "E4", AnnictID: 104, Number: new(4)}}
	first, err := f.service.RecordManuallyNow(t.Context(), f.pool, f.inserter, f.alice.UserID, program)
	require.NoError(t, err)
	require.Len(t, first.Destinations, 1)
	// 番組には第 3 話と第 4 話が結びついている。
	require.Equal(t, 1, first.Destinations[0].Failed)
	require.Equal(t, []string{annictThirdFailed, annictFourthRecorded}, pendingRecords(t, f, f.alice.UserID))

	f.annict.works[annictWorkID].Episodes = episodes
	again, err := f.service.RecordManuallyNow(t.Context(), f.pool, f.inserter, f.alice.UserID, program)
	require.NoError(t, err)
	require.Len(t, again.Destinations, 1)
	assert.Equal(t, 1, again.Destinations[0].Recorded, "only the failed episode is sent again")
	assert.Equal(t, []string{annictThirdRecorded, annictFourthRecorded}, pendingRecords(t, f, f.alice.UserID))

	// 記録できたエピソードは、もう一度頼んでも送らない。
	_, err = f.service.RecordManuallyNow(t.Context(), f.pool, f.inserter, f.alice.UserID, program)
	require.ErrorIs(t, err, animerecord.ErrAlreadyRecorded)
	f.inserter.mu.Lock()
	defer f.inserter.mu.Unlock()
	assert.Equal(t, []int64{1, 2}, f.inserter.deleted, "the delayed jobs are deleted after sending")
	assert.Empty(t, f.inserter.active)
}

// TestRecordManuallyNowHandsOverReported は、その場で送る間にプレイヤーの報告で同じ番組のエピソードが増えたら、
// 遅らせて入れたジョブを消した後に、すぐ始まるジョブを入れ直して送らせることを確認する (#2920)。
func TestRecordManuallyNowHandsOverReported(t *testing.T) {
	t.Parallel()
	f := newRecordFixture(t)
	f.connect(t, f.alice, animerecord.DestinationAnnict)
	f.inserter.unique = true
	// 番組には第 3 話と第 4 話が結びついている。第 3 話を送る間に、第 4 話の行がほかから作られたことにする。
	_, err := f.pool.Exec(t.Context(), `INSERT INTO anime_records (id, user_id, service_id, start_at, destination, syobocal_tid, episode_number,
		is_first, is_last, program_name, state, created_at, updated_at)
		VALUES ('0192f000-0000-7000-8000-0000000000aa', $1, $2, $3, 'annict', 6776, 4, $4, $4, 'テスト', 'pending', now(), now())`,
		f.alice.UserID, serviceID(), at(12, 0), false)
	require.NoError(t, err)
	program := noonProgramTarget()
	result, err := f.service.RecordManuallyNow(t.Context(), f.pool, f.inserter, f.alice.UserID, program)
	require.NoError(t, err)
	require.Len(t, result.Destinations, 1)
	assert.Equal(t, 1, result.Destinations[0].Recorded, "only the episode created by this request is sent")
	assert.Equal(t, []string{annictThirdRecorded, annictFourthPending}, pendingRecords(t, f, f.alice.UserID))
	f.inserter.mu.Lock()
	defer f.inserter.mu.Unlock()
	require.Len(t, f.inserter.scheduled, 2)
	assert.True(t, f.inserter.scheduled[1].IsZero(), "the job for the other episode starts at once")

	// ジョブは、ジョブが送った第 4 話だけを通知し、画面に結果を出した第 3 話は通知しない (#3295)。
	args := &animerecord.RecordArgs{UserID: f.alice.UserID, ServiceID: serviceID(), StartAt: at(12, 0), Destination: animerecord.DestinationAnnict}
	require.NoError(t, f.service.Record(t.Context(), f.pool, args, false))
	assert.Equal(t, []string{"anime_recorded:#4:/works/10/episodes/104"}, recordNotifications(t, f))
}

// nonNilStrings は、nil を空のスライスにそろえる。
func nonNilStrings(values []string) []string {
	if values == nil {
		return []string{}
	}

	return values
}

// notificationCount は、出した通知の数を返す。
func notificationCount(t *testing.T, f *recordFixture) int {
	t.Helper()

	var n int
	require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT count(*) FROM notification_events`).Scan(&n))

	return n
}

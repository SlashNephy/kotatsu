package main

import (
	"context"
	"fmt"
	"log/slog"
	"time"
	"uuid"

	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/testutil/faketuner"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/reserve"
)

const (
	// linkedEventID は、time-reservation-links で、アニメとドラマの作品に結びつける番組の eventId。
	linkedEventID = 40008
	// linkedRecordFor は、time-reservation-links の番組の長さ。録画を始めたときのコピーを見るだけなので、短くする。
	linkedRecordFor = 30 * time.Second
)

// timeReservationLinks は、アニメとドラマの作品に結びついた番組を番組の予約で録ると、録画に結びつきをコピーし、
// 同じサービスで同じ時刻に始まる時刻予約の録画にはコピーしないことと、どちらの録画にも予約した人を残すことを確認する (設計書 3.8、3.9、6.1)。
func timeReservationLinks(ctx context.Context, s *stack) error {
	serviceID, err := s.startRecordingStack(ctx)
	if err != nil {
		return err
	}
	network, service := int(serviceID/serviceIDBase), int(serviceID%serviceIDBase)
	startAt := time.Now().Add(leadTime).Truncate(time.Second)
	s.fake.AddProgram(&faketuner.Program{
		ID: faketuner.ProgramID(network, service, linkedEventID), EventID: linkedEventID, ServiceID: service, NetworkID: network,
		StartAt: startAt.UnixMilli(), Duration: linkedRecordFor.Milliseconds(), IsFree: true,
		Name: "E2E の作品に結びついた番組", Description: "", Extended: nil, Audios: nil, Video: nil, Series: nil,
		RelatedItems: []*faketuner.RelatedItem{},
	})
	err = s.eventually(ctx, "the program is imported", stepTimeout, func(ctx context.Context) (bool, error) {
		var n int
		err := s.pool.QueryRow(ctx, "SELECT count(*) FROM programs WHERE service_id = $1 AND event_id = $2", serviceID, linkedEventID).Scan(&n)

		return n == 1, err
	})
	if err != nil {
		return err
	}
	if err := s.linkProgram(ctx, serviceID, startAt); err != nil {
		return err
	}

	userID := id.New()
	if err := s.exec(ctx, `INSERT INTO users (id, username, display_name, role, created_at, updated_at) VALUES ($1, 'e2e', 'E2E', 'member', now(), now())`, userID); err != nil {
		return err
	}

	clk := clock.Real{}
	reservations := reserve.NewReservations(clk, audit.NewRecorder(clk))
	program, _, err := reservations.CreateProgram(ctx, s.pool, audit.User(userID), &reserve.ProgramInput{
		ServiceID: serviceID, EventID: linkedEventID, FollowEventRelay: false, Overrides: nil, EnableExisting: false,
	})
	if err != nil {
		return fmt.Errorf("failed to reserve the program: %w", err)
	}
	timed, err := reservations.CreateTime(ctx, s.pool, audit.User(userID), &reserve.TimeInput{
		ServiceID: serviceID, StartAt: startAt, EndAt: startAt.Add(linkedRecordFor), Name: "E2E の時刻予約", Overrides: nil,
	})
	if err != nil {
		return fmt.Errorf("failed to reserve the time: %w", err)
	}
	for _, r := range []struct {
		reservationID uuid.UUID
		want          int
	}{
		// 番組の予約の録画にコピーしたことも見て、結びつきを作れていないだけではないことを確認する。
		{reservationID: program.ID, want: 1},
		{reservationID: timed.ID, want: 0},
	} {
		rec := &recording{reservationID: r.reservationID, endAt: startAt.Add(linkedRecordFor), holder: ""}
		// 録画が始まる前は状態が空で、終わったものと区別できないので、始まるのを待ってから終わりを待つ。
		err := s.eventually(ctx, "a mikan starts recording", leadTime+stepTimeout, func(ctx context.Context) (bool, error) {
			state, err := s.state(ctx, rec)

			return err == nil && state.segments > 0, err
		})
		if err != nil {
			return err
		}
		if err := s.waitForEnd(ctx, rec, []string{stateCompleted, stateCompletedWithErrors}, 1); err != nil {
			return err
		}
		if err := s.checkLinks(ctx, rec, r.want); err != nil {
			return err
		}
		if err := s.checkRequester(ctx, rec, userID); err != nil {
			return err
		}
	}

	return nil
}

// linkProgram は、startAt に始まる番組を、アニメとドラマの作品に結びつける。照合は nekonote のジョブが行うので、ここでは結果を直に書く。
func (s *stack) linkProgram(ctx context.Context, serviceID int64, startAt time.Time) error {
	if err := s.exec(ctx, `INSERT INTO program_anime_matches (service_id, start_at, event_id, matched_at) VALUES ($1, $2, $3, now())`,
		serviceID, startAt, linkedEventID); err != nil {
		return err
	}
	if err := s.exec(ctx, `INSERT INTO program_anime_episodes (service_id, start_at, position, source, syobocal_tid, count_start, count_end, is_first, is_last)
		VALUES ($1, $2, 0, 'title', 1, 1, 1, false, false)`, serviceID, startAt); err != nil {
		return err
	}

	return s.exec(ctx, `INSERT INTO program_drama_matches (service_id, start_at, event_id, title_key, tmdb_series_id, season_number, episode_number,
		series_source, episode_source, matched_at) VALUES ($1, $2, $3, 'e2e', 1, 1, 1, 'search', 'title', now())`, serviceID, startAt, linkedEventID)
}

// checkLinks は、録画 rec の、アニメのエピソードとドラマの作品への結びつきの数が、どちらも want であることを確認する。
func (s *stack) checkLinks(ctx context.Context, rec *recording, want int) error {
	var kind string
	var anime, drama int
	err := s.pool.QueryRow(ctx, `SELECT res.kind,
		(SELECT count(*) FROM recording_anime_episodes a WHERE a.recording_id = r.id),
		(SELECT count(*) FROM recording_drama_matches d WHERE d.recording_id = r.id)
		FROM recordings r JOIN reservations res ON res.id = r.reservation_id WHERE r.reservation_id = $1`, rec.reservationID).Scan(&kind, &anime, &drama)
	if err != nil {
		return fmt.Errorf("failed to read the links of the recording: %w", err)
	}
	if anime != want || drama != want {
		return fmt.Errorf("the recording of the %s reservation has %d anime and %d drama links; want %d each", kind, anime, drama, want)
	}
	s.logger.InfoContext(ctx, "checked the links of the recording", slog.String("reservation", kind), slog.Int("anime", anime), slog.Int("drama", drama))

	return nil
}

// checkRequester は、録画 rec に、予約した人として userID だけが残っていることを確認する (#3274)。
func (s *stack) checkRequester(ctx context.Context, rec *recording, userID uuid.UUID) error {
	var total, matched int
	err := s.pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE q.user_id = $2)
		FROM recording_requesters q JOIN recordings r ON r.id = q.recording_id WHERE r.reservation_id = $1`, rec.reservationID, userID).Scan(&total, &matched)
	if err != nil {
		return fmt.Errorf("failed to read the users who requested the recording: %w", err)
	}
	if total != 1 || matched != 1 {
		return fmt.Errorf("the recording has %d requesters, %d of them the user who reserved it; want 1 and 1", total, matched)
	}

	return nil
}

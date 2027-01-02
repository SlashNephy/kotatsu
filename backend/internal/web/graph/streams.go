package graph

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/SlashNephy/kotatsu/internal/infra/registry"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/query"
	"github.com/SlashNephy/kotatsu/internal/usecase/auth"
	"github.com/SlashNephy/kotatsu/internal/usecase/kyusu"
	"github.com/SlashNephy/kotatsu/internal/usecase/scramble"
	"github.com/SlashNephy/kotatsu/internal/usecase/settings"
	"github.com/SlashNephy/kotatsu/internal/usecase/stream"
	"github.com/SlashNephy/kotatsu/internal/web/graph/model"
)

// createStreamURL は、サービスか録画の、署名付きの映像の URL を発行する (設計書 7.6、9.6)。
// 映像を見ることは誰にでも許されているので、管理者が外部プレイヤー用の URL を有効にしていれば (#1755)、ログインしている人に発行する。
func (r *Resolver) createStreamURL(ctx context.Context, target string) (*model.StreamURL, error) {
	principal, err := viewer(ctx)
	if err != nil {
		return nil, err
	}
	if r.streamSigner == nil {
		return nil, errors.New("stream URL signer is not configured")
	}
	system, err := settings.Load(ctx, r.db)
	if err != nil {
		return nil, err
	}
	if !system.ExternalPlayerURLsEnabled {
		return nil, NewError(CodeForbidden, "external player URLs are disabled by the administrator")
	}
	resource, err := r.streamResource(ctx, target)
	if err != nil {
		return nil, err
	}
	// URL ごとに記録を残し、署名に記録の ID を含める。管理者は、記録を消して、この URL だけを取り消せる (#1757)。
	urlID := id.New()
	signed := r.streamSigner.Sign(resource.path, principal.UserID, urlID, r.clock.Now().Add(resource.lifetime))
	err = r.streamURLs.Create(ctx, actorOf(ctx, principal), &auth.NewStreamURL{
		ID: urlID, UserID: principal.UserID, Resource: resource.path, TargetName: resource.name, ExpiresAt: signed.ExpiresAt,
	})
	if errors.Is(err, auth.ErrTooManyStreamURLs) {
		return nil, NewError(CodeConflict, fmt.Sprintf("at most %d stream URLs can be issued at a time", auth.MaxStreamURLsPerUser))
	}
	if err != nil {
		return nil, err
	}

	return &model.StreamURL{URL: signed.URL, ExpiresAt: signed.ExpiresAt}, nil
}

// streamTarget は、署名付き URL を発行する対象。
type streamTarget struct {
	// path は、映像のパス。
	path string
	// name は、URL の記録に残す、サービス名か録画の名前 (#1757)。
	name string
	// lifetime は、署名付き URL の有効期限の長さ。
	lifetime time.Duration
}

// streamResource は、Service か Recording の ID から、署名付き URL を発行する対象を返す。ないものの URL は発行しない。
// 期限は、ライブなら一律の長さ、録画なら録画の長さに少し足した長さにする (#1756)。録画中の録画も、予定の長さで決める。
func (r *Resolver) streamResource(ctx context.Context, target string) (*streamTarget, error) {
	typeName, _, err := ParseGlobalID(target)
	if err != nil {
		return nil, NewError(CodeBadUserInput, "invalid target ID")
	}
	q := r.queries
	switch typeName {
	case serviceType:
		serviceID, err := parseServiceGlobalID(target)
		if err != nil {
			return nil, err
		}
		services, err := q.ListGuideServices(ctx, query.ListGuideServicesParams{
			IncludeHidden: true, IncludeGone: true, MediaServiceTypes: []int64{}, IDs: []int64{serviceID}, Now: r.clock.Now(),
		})
		if err != nil {
			return nil, fmt.Errorf("failed to look up the service: %w", err)
		}
		if len(services) == 0 {
			return nil, NewError(CodeNotFound, "service not found")
		}

		return &streamTarget{path: stream.ServicePath(serviceID), name: services[0].Name, lifetime: stream.LiveURLLifetime}, nil
	case recordingType:
		recordingID, err := parseRecordingID(target)
		if err != nil {
			return nil, err
		}
		rows, err := q.ListRecordingsByIDs(ctx, []uuid.UUID{recordingID})
		if err != nil {
			return nil, fmt.Errorf("failed to look up the recording: %w", err)
		}
		if len(rows) == 0 {
			return nil, NewError(CodeNotFound, "recording not found")
		}

		return &streamTarget{
			path: stream.RecordingPath(recordingID), name: rows[0].Name,
			lifetime: stream.RecordingURLLifetime(rows[0].EndAt.Sub(rows[0].StartAt)),
		}, nil
	default:
		return nil, NewError(CodeBadUserInput, "target must be a Service or Recording ID")
	}
}

// serverTime は、tenban の今の時刻を返す (#2665)。
func (r *Resolver) serverTime(ctx context.Context) (time.Time, error) {
	if _, err := viewer(ctx); err != nil {
		return time.Time{}, err
	}

	return r.clock.Now(), nil
}

// transcoding は、サーバー側でのトランスコードを使えるかと、選べる画質を返す (設計書 7.1)。
// kyusu は、トランスコードできるときだけ登録簿に載るので、生きている kyusu がいれば使えるとみなす。
func (r *Resolver) transcoding(ctx context.Context) (*model.Transcoding, error) {
	if _, err := viewer(ctx); err != nil {
		return nil, err
	}
	// 登録簿を読むだけなので、このインスタンスの ID は使わない。
	instances, err := registry.New(r.db, r.clock, uuid.Nil()).ListAlive(ctx, kyusu.Role)
	if err != nil {
		return nil, err
	}
	presets := make([]*model.StreamPreset, 0, len(kyusu.Presets()))
	for _, preset := range kyusu.Presets() {
		presets = append(presets, &model.StreamPreset{
			Name: preset.Name, Height: preset.Height, VideoBitrate: preset.VideoBitrate, Codec: preset.Codec, Passthrough: preset.Passthrough,
		})
	}

	return &model.Transcoding{Available: len(instances) > 0, Presets: presets}, nil
}

// bs4kChannelType は、BS4K のチャンネル種別。Mahiron が返す (設計書 3.1)。
const bs4kChannelType = "BS4K"

// bs8kServiceID は、チャンネル種別が BS4K と同じ、8K のサービスの ID。
const bs8kServiceID = 1100102

// videoFormat は、映像の解像度 (分からなければ nil)、サービス、チャンネル種別から、映像の種類を決める (#806)。
// チャンネル種別では 4K と 8K を見分けられないので、8K のサービスは、2160p と分かっているときを除き、SHV にする。
// BS4K のチャンネルは、番組の解像度が分からなくても、2K と書かれていても、MPEG-2 ではないので UHD にする。
func videoFormat(resolution *string, serviceID int64, channelType string) model.VideoFormat {
	switch {
	case resolution != nil && *resolution == "4320p":
		return model.VideoFormatShv
	case resolution != nil && *resolution == "2160p":
		return model.VideoFormatUhd
	case serviceID == bs8kServiceID:
		return model.VideoFormatShv
	case channelType == bs4kChannelType:
		return model.VideoFormatUhd
	default:
		return model.VideoFormatHd
	}
}

// serviceVideoFormat は、サービスで放送中の番組の映像の種類を返す。放送中の番組がなければ、サービスとチャンネル種別から決める。
func (r *Resolver) serviceVideoFormat(ctx context.Context, obj *model.Service) (model.VideoFormat, error) {
	resolution, err := r.queries.GetPresentVideoResolution(ctx, query.GetPresentVideoResolutionParams{
		ServiceID: obj.MirakurunID(), Now: r.clock.Now(),
	})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("failed to get the video resolution of the present program: %w", err)
	}

	return videoFormat(resolution, obj.MirakurunID(), obj.ChannelTypeKey), nil
}

// recordingVideoFormat は、録画の映像の種類を、録画の解像度と、サービスとそのチャンネル種別から返す。
func (r *Resolver) recordingVideoFormat(ctx context.Context, obj *model.Recording) (model.VideoFormat, error) {
	service, err := loadersFrom(ctx).Services.Load(ctx, obj.ServiceKey)()
	if err != nil {
		return "", err
	}

	return videoFormat(obj.VideoResolution, service.ID, service.ChannelType), nil
}

// errLiveRatesUnavailable は、内訳を数えられない (セッションを渡されない、kyusu を使えないなど) ときのエラー。
var errLiveRatesUnavailable = errors.New("live stream rates are unavailable")

// subscribeLiveStreamRates は、kyusu の経路のライブのサービス service の、PID の種類ごとのビットレートを送る (#812)。
// kyusu がセッション session の上流の TS を数えたものを送る (#2665)。tenban は、チューナーサーバーへのストリームを別に開かない。
// session を渡されなければ、数えるところがないので失敗する。ブラウザが TS を受け取る経路ではブラウザが数え、
// kyusu の経路でバッファを再生している間は timeshiftStreamRates を問い合わせる。
func (r *Resolver) subscribeLiveStreamRates(ctx context.Context, service string, session *model.LiveStreamSessionInput) (<-chan *model.LiveStreamRates, error) {
	if _, err := viewer(ctx); err != nil {
		return nil, err
	}
	serviceID, err := parseServiceGlobalID(service)
	if err != nil {
		return nil, err
	}
	rates, err := r.watchLiveStreamRates(ctx, serviceID, session)
	if err != nil {
		return nil, err
	}
	out := make(chan *model.LiveStreamRates, 1)
	go func() {
		defer close(out)
		for rate := range rates {
			select {
			case out <- liveStreamRatesOf(rate):
			case <-ctx.Done():
				return
			}
		}
	}()

	return out, nil
}

// watchLiveStreamRates は、kyusu が数えた内訳のチャネルを返す。
func (r *Resolver) watchLiveStreamRates(ctx context.Context, serviceID int64, session *model.LiveStreamSessionInput) (<-chan *stream.LiveRates, error) {
	if session == nil || r.kyusuRates == nil {
		return nil, errLiveRatesUnavailable
	}
	rates, err := r.kyusuRates.Watch(ctx, serviceID, session.Preset, strconv.Itoa(session.Audio))
	if errors.Is(err, kyusu.ErrUnknownSession) {
		return nil, NewError(CodeBadUserInput, "unknown preset or audio")
	}

	return rates, err
}

// timeshiftStreamRates は、サービス service のタイムシフトのバッファの、放送時刻 at の位置の内訳を返す (#2665)。
// kyusu の経路でバッファを再生している間に、画面が 1 秒ごとに問い合わせる。数えられなければ false を返し、GraphQL では null にする。
func (r *Resolver) timeshiftStreamRates(ctx context.Context, service string, at time.Time) (*model.TimeshiftStreamRates, bool, error) {
	if _, err := viewer(ctx); err != nil {
		return nil, false, err
	}
	serviceID, err := parseServiceGlobalID(service)
	if err != nil {
		return nil, false, err
	}
	rates, err := r.timeshiftRates.Measure(ctx, serviceID, at)
	switch {
	case errors.Is(err, stream.ErrNoTimeshiftRates), errors.Is(err, stream.ErrTimeshiftNotFound), errors.Is(err, stream.ErrNotMounted):
		return nil, false, nil
	case errors.Is(err, context.Canceled):
		// 画面が問い合わせを取り消した (「情報」を閉じた、バッファの再生をやめた) ので、警告しない。
		return nil, false, nil
	case err != nil:
		r.logger.WarnContext(ctx, "failed to count the timeshift buffer", slog.Int64("service_id", serviceID), slog.Any("error", err))

		return nil, false, nil
	}

	return &model.TimeshiftStreamRates{
		VideoBps:   int(rates.BPS.Video),
		AudioBps:   int(rates.BPS.Audio),
		OtherBps:   int(rates.BPS.Other),
		PsiBps:     int(rates.BPS.PSI),
		UnknownBps: int(rates.BPS.Unknown),
		TotalBps:   int(rates.TotalBPS),
	}, true, nil
}

// subscribeLiveStreamScrambled は、ライブのサービスが、スクランブルされたまま届くと決めたら送る (設計書 7.1、#1517)。viewerEvents に載せる。
// 購読を始めたときにサービスごとに最後に決めた日時を控え、それより後に決めたものだけを送る。前に見た人の判定で、今の視聴を止めないためである。
// 変更の通知が設定されていなければ、何も送らない。
func (r *Resolver) subscribeLiveStreamScrambled(ctx context.Context) (<-chan *model.LiveStreamScrambled, error) {
	out := make(chan *model.LiveStreamScrambled, 1)
	if r.changes == nil || r.db == nil {
		return out, nil
	}
	// 決めた日時を読む前に購読し、読んだ後に決めたものを取りこぼさないようにする。
	wake, unsubscribe := r.changes.Subscribe()
	channelVersion := r.changes.Version(scramble.NotifyChannel)
	last, err := r.liveScramble.Verdicts(ctx)
	if err != nil {
		unsubscribe()

		return nil, err
	}
	go func() {
		defer close(out)
		defer unsubscribe()
		for {
			select {
			case <-ctx.Done():
				return
			case <-wake:
			}
			latest := r.changes.Version(scramble.NotifyChannel)
			if latest <= channelVersion {
				continue
			}
			channelVersion = latest
			verdicts, err := r.liveScramble.Verdicts(ctx)
			if err != nil {
				// 閉じれば、クライアントがつなぎ直す。
				return
			}
			for _, serviceID := range slices.Sorted(maps.Keys(verdicts)) {
				decidedAt := verdicts[serviceID]
				if previous, ok := last[serviceID]; ok && !decidedAt.After(previous) {
					continue
				}
				last[serviceID] = decidedAt
				event := &model.LiveStreamScrambled{Service: GlobalID(serviceType, strconv.FormatInt(serviceID, 10)), DecidedAt: decidedAt}
				select {
				case <-ctx.Done():
					return
				case out <- event:
				}
			}
		}
	}()

	return out, nil
}

// liveStreamRatesOf は、ライブのサービスの内訳を、GraphQL の型にする。
func liveStreamRatesOf(rate *stream.LiveRates) *model.LiveStreamRates {
	rates := &model.LiveStreamRates{
		VideoBps:       int(rate.BPS.Video),
		AudioBps:       int(rate.BPS.Audio),
		OtherBps:       int(rate.BPS.Other),
		PsiBps:         int(rate.BPS.PSI),
		UnknownBps:     int(rate.BPS.Unknown),
		TotalBps:       int(rate.TotalBPS),
		Drops:          rate.Drops,
		Errors:         rate.Errors,
		Scrambled:      rate.Scrambled,
		BroadcastClock: nil,
		ServerTime:     rate.ServerTime,
	}
	if rate.Clock != nil {
		rates.BroadcastClock = &model.BroadcastClock{Pcr: rate.Clock.PCR, ReceivedAt: rate.Clock.ReceivedAt}
	}

	return rates
}

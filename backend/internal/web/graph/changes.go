package graph

import (
	"context"
	"errors"
	"slices"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/notify"
	"github.com/SlashNephy/kotatsu/internal/usecase/animerecord"
	"github.com/SlashNephy/kotatsu/internal/usecase/assign"
	"github.com/SlashNephy/kotatsu/internal/usecase/dramarecord"
	"github.com/SlashNephy/kotatsu/internal/usecase/epg"
	"github.com/SlashNephy/kotatsu/internal/usecase/notification"
	"github.com/SlashNephy/kotatsu/internal/usecase/player"
	"github.com/SlashNephy/kotatsu/internal/usecase/reserve"
	"github.com/SlashNephy/kotatsu/internal/usecase/rule"
	"github.com/SlashNephy/kotatsu/internal/usecase/scramble"
	"github.com/SlashNephy/kotatsu/internal/usecase/tunerstate"
	"github.com/SlashNephy/kotatsu/internal/usecase/usersettings"
	"github.com/SlashNephy/kotatsu/internal/web/graph/model"
)

// Changes は、ロール間の変更の通知を、subscription の購読者に通知する。*notify.Broadcaster が満たす。
type Changes interface {
	// Subscribe は、変更があると値を受け取れるチャンネルと、購読をやめる関数を返す。
	Subscribe() (<-chan struct{}, func())
	// Version は、チャンネルの今のバージョンを返す。
	Version(channel string) int64
}

// errChangesUnavailable は、変更の通知が設定されていないことを表す。
var errChangesUnavailable = errors.New("change notifications are not configured")

// dataChannel は、dataChanged で通知するデータの種類と、変更の通知のチャンネルの対応。adminOnly のものは、管理者にだけ通知する。
type dataChannel struct {
	channel   model.DataChannel
	notify    string
	adminOnly bool
}

// dataChannels は、dataChanged で通知するデータの種類の一覧。
func dataChannels() []dataChannel {
	return []dataChannel{
		{channel: model.DataChannelEpg, notify: epg.NotifyChannel, adminOnly: false},
		{channel: model.DataChannelRules, notify: rule.NotifyChannel, adminOnly: false},
		{channel: model.DataChannelReservations, notify: reserve.NotifyChannel, adminOnly: false},
		{channel: model.DataChannelAssignments, notify: assign.NotifyChannel, adminOnly: false},
		{channel: model.DataChannelReservationConflicts, notify: assign.ConflictChannel, adminOnly: false},
		{channel: model.DataChannelTuners, notify: tunerstate.NotifyChannel, adminOnly: false},
		{channel: model.DataChannelRecordings, notify: notify.RecordingsChannel, adminOnly: false},
		{channel: model.DataChannelAnimeFollowing, notify: animerecord.FollowingNotifyChannel, adminOnly: false},
		{channel: model.DataChannelAnimeWishlist, notify: animerecord.WishlistNotifyChannel, adminOnly: false},
		{channel: model.DataChannelDramaWatchlist, notify: dramarecord.WatchlistNotifyChannel, adminOnly: false},
		{channel: model.DataChannelAdmin, notify: notify.AuditChannel, adminOnly: true},
	}
}

// WatchedChannels は、subscription で通知するのに使う、変更の通知のチャンネルを返す。tenban は、これらを見張る。
func WatchedChannels() []string {
	channels := make([]string, 0, len(dataChannels())+4)
	for _, c := range dataChannels() {
		channels = append(channels, c.notify)
	}

	return append(channels, notification.NotifyChannel, usersettings.NotifyChannel, player.NotifyChannel, scramble.NotifyChannel)
}

// subscribeDataChanges は、購読を始めたときに今のバージョンを送り、その後はバージョンが上がったデータの種類を送る。
func (r *Resolver) subscribeDataChanges(ctx context.Context) (<-chan *model.DataChange, error) {
	principal, err := viewer(ctx)
	if err != nil {
		return nil, err
	}
	if r.changes == nil {
		return nil, errChangesUnavailable
	}
	channels := dataChannels()
	if principal.Role != domain.RoleAdmin {
		channels = slices.DeleteFunc(channels, func(c dataChannel) bool { return c.adminOnly })
	}
	// バージョンを読む前に購読し、読んだ後の変更を取りこぼさないようにする。
	wake, unsubscribe := r.changes.Subscribe()
	last := map[model.DataChannel]int64{}
	for _, c := range channels {
		last[c.channel] = r.changes.Version(c.notify)
	}

	out := make(chan *model.DataChange, len(channels))
	go func() {
		defer close(out)
		defer unsubscribe()
		send := func(change *model.DataChange) bool {
			select {
			case <-ctx.Done():
				return false
			case out <- change:
				return true
			}
		}
		for _, c := range channels {
			if !send(&model.DataChange{Channel: c.channel, Version: int(last[c.channel])}) {
				return
			}
		}
		for {
			select {
			case <-ctx.Done():
				return
			case <-wake:
			}
			for _, c := range channels {
				version := r.changes.Version(c.notify)
				if version <= last[c.channel] {
					continue
				}
				last[c.channel] = version
				if !send(&model.DataChange{Channel: c.channel, Version: int(version)}) {
					return
				}
			}
		}
	}()

	return out, nil
}

// subscribeUnreadNotificationCount は、購読を始めたときに未読の通知の数を送り、その後は数が変わったときに送る。
// 通知が増えるか既読にするたびに、購読者ごとに数を読み直す。
func (r *Resolver) subscribeUnreadNotificationCount(ctx context.Context) (<-chan int, error) {
	principal, err := viewer(ctx)
	if err != nil {
		return nil, err
	}
	if r.changes == nil {
		return nil, errChangesUnavailable
	}
	// 数を読む前に購読し、読んだ後の変更を取りこぼさないようにする。
	wake, unsubscribe := r.changes.Subscribe()
	version := r.changes.Version(notification.NotifyChannel)
	count, err := r.queries.UnreadNotificationCount(ctx, principal.UserID)
	if err != nil {
		unsubscribe()

		return nil, err
	}

	out := make(chan int, 1)
	out <- count
	go func() {
		defer close(out)
		defer unsubscribe()
		for {
			select {
			case <-ctx.Done():
				return
			case <-wake:
			}
			latest := r.changes.Version(notification.NotifyChannel)
			if latest <= version {
				continue
			}
			version = latest
			current, err := r.queries.UnreadNotificationCount(ctx, principal.UserID)
			if err != nil {
				// 読めなければ、購読を終える。クライアントは、購読し直して今の数を受け取る。
				return
			}
			if current == count {
				continue
			}
			count = current
			select {
			case <-ctx.Done():
				return
			case out <- count:
			}
		}
	}()

	return out, nil
}

// subscribeViewerSettings は、購読を始めたときにログイン中のユーザーの設定のバージョンを送り、その後はバージョンが上がったときに送る。
// ほかのユーザーが設定を変えたときは、バージョンを読み直すだけで、何も送らない。
func (r *Resolver) subscribeViewerSettings(ctx context.Context) (<-chan int, error) {
	principal, err := viewer(ctx)
	if err != nil {
		return nil, err
	}
	if r.changes == nil {
		return nil, errChangesUnavailable
	}
	// バージョンを読む前に購読し、読んだ後の変更を取りこぼさないようにする。
	wake, unsubscribe := r.changes.Subscribe()
	channelVersion := r.changes.Version(usersettings.NotifyChannel)
	version, err := r.queries.UserSettingsVersion(ctx, principal.UserID)
	if err != nil {
		unsubscribe()

		return nil, err
	}

	out := make(chan int, 1)
	out <- int(version)
	go func() {
		defer close(out)
		defer unsubscribe()
		for {
			select {
			case <-ctx.Done():
				return
			case <-wake:
			}
			latest := r.changes.Version(usersettings.NotifyChannel)
			if latest <= channelVersion {
				continue
			}
			channelVersion = latest
			current, err := r.queries.UserSettingsVersion(ctx, principal.UserID)
			if err != nil {
				// 読めなければ、購読を終える。クライアントは、購読し直して今のバージョンを受け取る。
				return
			}
			if current <= version {
				continue
			}
			version = current
			select {
			case <-ctx.Done():
				return
			case out <- int(version):
			}
		}
	}()

	return out, nil
}

// subscribeViewerEvents は、データの変更、設定のバージョン、未読の通知の数を、1 つの購読にまとめて送る。
// どれかの購読が終わったら、まとめた購読も終え、クライアントにつなぎ直させる。
func (r *Resolver) subscribeViewerEvents(ctx context.Context) (<-chan *model.ViewerEvent, error) {
	principal, err := viewer(ctx)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	data, err := r.subscribeDataChanges(ctx)
	if err != nil {
		cancel()

		return nil, err
	}
	settings, err := r.subscribeViewerSettings(ctx)
	if err != nil {
		cancel()

		return nil, err
	}
	unread, err := r.subscribeUnreadNotificationCount(ctx)
	if err != nil {
		cancel()

		return nil, err
	}
	scrambled, err := r.subscribeLiveStreamScrambled(ctx)
	if err != nil {
		cancel()

		return nil, err
	}
	// draining は、この tenban を止める前の通知 (#1085)。一度送ったら、もう待たない。
	var draining <-chan struct{}
	if r.drain != nil {
		draining = r.drain.Draining()
	}
	out := make(chan *model.ViewerEvent, cap(data)+3)
	// ほかのタブで別のユーザーに切り替わった画面が気づけるよう、始めに、購読しているユーザーを送る (#3326)。
	out <- &model.ViewerEvent{
		ViewerID: new(GlobalID(userType, principal.UserID.String())), DataChange: nil, ViewerSettingsVersion: nil,
		UnreadNotificationCount: nil, StreamsDraining: nil, LiveStreamScrambled: nil,
	}
	go func() {
		defer close(out)
		defer cancel()
		for {
			var event *model.ViewerEvent
			select {
			case <-ctx.Done():
				return
			case <-draining:
				draining = nil
				event = &model.ViewerEvent{ViewerID: nil, DataChange: nil, ViewerSettingsVersion: nil, UnreadNotificationCount: nil, StreamsDraining: new(true), LiveStreamScrambled: nil}
			case change, ok := <-data:
				if !ok {
					return
				}
				event = &model.ViewerEvent{ViewerID: nil, DataChange: change, ViewerSettingsVersion: nil, UnreadNotificationCount: nil, StreamsDraining: nil, LiveStreamScrambled: nil}
			case version, ok := <-settings:
				if !ok {
					return
				}
				event = &model.ViewerEvent{ViewerID: nil, DataChange: nil, ViewerSettingsVersion: &version, UnreadNotificationCount: nil, StreamsDraining: nil, LiveStreamScrambled: nil}
			case count, ok := <-unread:
				if !ok {
					return
				}
				event = &model.ViewerEvent{ViewerID: nil, DataChange: nil, ViewerSettingsVersion: nil, UnreadNotificationCount: &count, StreamsDraining: nil, LiveStreamScrambled: nil}
			case verdict, ok := <-scrambled:
				if !ok {
					return
				}
				event = &model.ViewerEvent{ViewerID: nil, DataChange: nil, ViewerSettingsVersion: nil, UnreadNotificationCount: nil, StreamsDraining: nil, LiveStreamScrambled: verdict}
			}
			select {
			case <-ctx.Done():
				return
			case out <- event:
			}
		}
	}()

	return out, nil
}

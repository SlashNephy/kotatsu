package lineup

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/domain/tunerserver"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/usecase/notification"
)

// DefaultCheckInterval は、放送の構成とチューナーサーバーの一覧を比較する間隔 (設計書 付録 A)。
// 通知するのは、同じ version の食い違いを DefaultRecheckInterval あけて 2 回読んだときなので、それより十分短くする。
const DefaultCheckInterval = 10 * time.Minute

// kindTerrestrial は、地上波の通知の種別。
const kindTerrestrial = "GR"

// payloadKind は、通知の payload の、種別 (BS、CS、GR などのチャンネル種別) のキー。
const payloadKind = "kind"

// payloadAddedServices と payloadRemovedServices は、通知の payload の、新しい局と終わった局を書いた文字列の並びのキー (#2034)。
const (
	payloadAddedServices   = "addedServices"
	payloadRemovedServices = "removedServices"
)

// systemStatusURL は、通知を押したときに開く、システムの状態の画面のパス。
const systemStatusURL = "/admin/system"

// ServiceLister は、チューナーサーバーのサービスの一覧を返す。tunerserver.Client が満たす。
type ServiceLister interface {
	Services(ctx context.Context) ([]*tunerserver.Service, error)
}

var _ ServiceLister = tunerserver.Client(nil)

// Checker は、mikan が DB に書いた衛星の構成 (broadcast_lineups) と地上波のネットワークのサービス (terrestrial_lineups) を、
// チューナーサーバーのテレビのサービスと定期的に比較し、食い違いを管理者に通知する (#1519、設計書 6.2)。neko で動かす。
// あわせて、録画の結果から、続けて選局できないチャンネルを決めて通知する。
//
// 比較した状態 (衛星の確認済みの version と 1 回目に見た食い違い、地上波の通知した食い違い、通知した続けて選局できないチャンネル) は、
// プロセスの中だけに持つ。
// 再起動したら、続いている食い違いも、もう一度通知する (衛星は 2 回読み直したところで)。
type Checker struct {
	pool     *pgxpool.Pool
	services ServiceLister
	clock    clock.Clock
	logger   *slog.Logger
	interval time.Duration
	comparer *Comparer
	// known は、前に比較したチューナーサーバーのテレビのサービスの集合の指紋。変わったら (スキャンし直したら)、比較し直す。
	known string
	// terrestrial は、地上波のネットワークごとの、通知した食い違い。同じ食い違いを繰り返し通知しない。
	terrestrial map[uint16]string
	// terrestrialKnown は、地上波のネットワークごとの、チューナーサーバーのテレビのサービスと、それが変わったのに気づいた時刻。
	terrestrialKnown map[uint16]terrestrialKnown
	// tuningRule は、続けて選局できないチャンネルを決める規則。
	tuningRule UnreachableRule
	// unreachable は、チャンネル種別ごとの、通知した続けて選局できないチャンネルの組。同じ組を繰り返し通知しない。
	unreachable map[string]string
}

// terrestrialKnown は、チューナーサーバーの、地上波の 1 つのネットワークのテレビのサービス。
type terrestrialKnown struct {
	services map[uint16]bool
	// changedAt は、サービスが前に比較したときから変わったのに気づいた時刻。変わっていなければ零値。
	changedAt time.Time
}

// NewChecker は、Checker を返す。interval が 0 以下なら DefaultCheckInterval を使う。
func NewChecker(pool *pgxpool.Pool, services ServiceLister, clk clock.Clock, logger *slog.Logger, interval time.Duration) *Checker {
	if interval <= 0 {
		interval = DefaultCheckInterval
	}

	return &Checker{
		pool: pool, services: services, clock: clk, logger: logger, interval: interval,
		comparer: NewComparer(clk, DefaultRecheckInterval), known: "", terrestrial: map[uint16]string{}, terrestrialKnown: map[uint16]terrestrialKnown{},
		tuningRule:  UnreachableRule{SameRoundInterval: DefaultSameRoundInterval, Threshold: DefaultUnreachableThreshold},
		unreachable: map[string]string{},
	}
}

// Run は、ctx が終わるまで、interval ごとに比較する。比較するのに失敗しても止まらず、ログに出して次の回を待つ。
func (c *Checker) Run(ctx context.Context) error {
	ticker := time.NewTicker(c.interval)
	defer ticker.Stop()
	for {
		if err := c.Check(ctx); err != nil && ctx.Err() == nil {
			c.logger.WarnContext(ctx, "failed to check the broadcast lineups", slog.Any("error", err))
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// Check は、1 回比較し、通知する食い違いがあれば、有効な管理者に通知する。
// チューナーサーバーが空の一覧を返したときは、何もしない。起動直後や不調で、空を返すことがあるからである。
func (c *Checker) Check(ctx context.Context) error {
	services, err := c.services.Services(ctx)
	if err != nil {
		return fmt.Errorf("failed to list the services of the tuner server: %w", err)
	}
	if len(services) == 0 {
		return nil
	}
	q := sqlc.New(c.pool)

	// どれかが失敗しても、ほかの比較は進める。
	return errors.Join(
		c.checkSatellites(ctx, q, registeredTV(services), namesOf(services)),
		c.checkTerrestrial(ctx, q, services),
		c.checkTuning(ctx, q, services),
	)
}

// checkSatellites は、衛星の構成を、チューナーサーバーの衛星のテレビのサービス known と比較する。known がなければ比較しない。
// names は、チューナーサーバーのサービスの名前で、終わった局を書くのに使う。
func (c *Checker) checkSatellites(ctx context.Context, q *sqlc.Queries, known []Known, names map[Known]string) error {
	if len(known) == 0 {
		return nil
	}
	if fingerprint := fingerprintOf(known); fingerprint != c.known {
		c.comparer.Forget()
		c.known = fingerprint
	}
	observations, err := Load(ctx, q)
	if err != nil {
		return fmt.Errorf("failed to load the broadcast lineups: %w", err)
	}
	activities, err := LoadActivities(ctx, q)
	if err != nil {
		return fmt.Errorf("failed to load the service activities: %w", err)
	}
	for _, loaded := range observations {
		obs := WithoutUnconfirmed(loaded, activities, known)
		change, ok := c.comparer.Observe(obs, known)
		if !ok {
			continue
		}
		c.logger.InfoContext(ctx, "the broadcast lineup differs from the tuner server",
			slog.String("kind", string(change.Kind)), slog.Int("network_id", int(change.NetworkID)),
			slog.Int("added", change.Added), slog.Int("removed", change.Removed))
		payload := map[string]any{
			payloadKind: string(change.Kind), "networkId": int(change.NetworkID), "added": change.Added, "removed": change.Removed,
			payloadAddedServices:   satelliteAddedLabels(obs, change.AddedServiceIDs),
			payloadRemovedServices: registeredLabels(change.NetworkID, change.RemovedServiceIDs, names),
		}
		if err := c.notify(ctx, q, payload); err != nil {
			// 通知できなかったら、次の回にもう一度通知する。
			c.comparer.Unconfirm(obs)

			return err
		}
	}

	return nil
}

// checkTerrestrial は、地上波のネットワークのサービスを、チューナーサーバーの同じネットワークのテレビのサービスと比較する (#1519)。
// 違えば保存して通知し、同じになれば破棄する。続いている間は、同じ食い違いを繰り返し通知しない。
// チューナーサーバーにないネットワークは比較しない (スキャンし直して、チャンネルを消したときなど)。
func (c *Checker) checkTerrestrial(ctx context.Context, q *sqlc.Queries, services []*tunerserver.Service) error {
	observations, err := LoadTerrestrial(ctx, q)
	if err != nil {
		return fmt.Errorf("failed to load the terrestrial lineups: %w", err)
	}
	registered, channels := registeredTerrestrial(services)
	names := namesOf(services)
	for _, obs := range observations {
		known, ok := registered[obs.NetworkID]
		if !ok {
			delete(c.terrestrial, obs.NetworkID)

			continue
		}
		added, removed := diffServices(obs.Services, known)
		// スキャンし直して増えた局は、その後に放送を読むまで、終わった局と見分けられないので数えない。
		if !obs.ObservedAt.After(c.terrestrialChangedAt(obs.NetworkID, known)) {
			removed = []uint16{}
		}
		if len(added) == 0 && len(removed) == 0 {
			delete(c.terrestrial, obs.NetworkID)

			continue
		}
		difference := fmt.Sprint(added, removed)
		if c.terrestrial[obs.NetworkID] == difference {
			continue
		}
		c.logger.InfoContext(ctx, "the terrestrial services differ from the tuner server",
			slog.Int("network_id", int(obs.NetworkID)), slog.String("channel", channels[obs.NetworkID]),
			slog.Int("added", len(added)), slog.Int("removed", len(removed)))
		payload := map[string]any{
			payloadKind: kindTerrestrial, "networkId": int(obs.NetworkID), "channel": channels[obs.NetworkID],
			"added": len(added), "removed": len(removed),
			payloadAddedServices:   broadcastLabels(obs.Services, added),
			payloadRemovedServices: registeredLabels(obs.NetworkID, removed, names),
		}
		if err := c.notify(ctx, q, payload); err != nil {
			return err
		}
		c.terrestrial[obs.NetworkID] = difference
	}

	return nil
}

// terrestrialChangedAt は、チューナーサーバーの、ネットワーク networkID のテレビのサービスが known に変わったのに気づいた時刻を返す。
// 初めて比較するか、前から変わっていなければ、零値か、前に変わった時刻を返す。
func (c *Checker) terrestrialChangedAt(networkID uint16, known map[uint16]bool) time.Time {
	previous, ok := c.terrestrialKnown[networkID]
	if ok && maps.Equal(previous.services, known) {
		return previous.changedAt
	}
	changedAt := time.Time{}
	if ok {
		changedAt = c.clock.Now()
	}
	c.terrestrialKnown[networkID] = terrestrialKnown{services: known, changedAt: changedAt}

	return changedAt
}

// registeredTerrestrial は、チューナーサーバーの地上波のサービスを、ネットワークごとのテレビのサービスの集合と、
// ネットワークのチャンネルにまとめる。テレビのサービスがなくても、ネットワークがあれば空の集合を返す。
func registeredTerrestrial(services []*tunerserver.Service) (map[uint16]map[uint16]bool, map[uint16]string) {
	registered := map[uint16]map[uint16]bool{}
	channels := map[uint16]string{}
	for _, service := range services {
		if service == nil || service.NetworkID < 0 || service.NetworkID > 0xffff || service.ServiceID < 0 || service.ServiceID > 0xffff {
			continue
		}
		networkID := uint16(service.NetworkID)
		if !isTerrestrial(networkID) {
			continue
		}
		if registered[networkID] == nil {
			registered[networkID] = map[uint16]bool{}
		}
		if service.Type == serviceTypeTV {
			registered[networkID][uint16(service.ServiceID)] = true
		}
		if service.Channel != nil && channels[networkID] == "" {
			channels[networkID] = service.Channel.Channel
		}
	}

	return registered, channels
}

// diffServices は、放送のテレビのサービス broadcast と、チューナーサーバーの known の食い違いを、service_id の昇順で返す。
func diffServices(broadcast []Service, known map[uint16]bool) ([]uint16, []uint16) {
	onAir := map[uint16]bool{}
	for _, service := range broadcast {
		if service.ServiceType == serviceTypeTV {
			onAir[service.ServiceID] = true
		}
	}
	added := []uint16{}
	for id := range onAir {
		if !known[id] {
			added = append(added, id)
		}
	}
	removed := []uint16{}
	for id := range known {
		if !onAir[id] {
			removed = append(removed, id)
		}
	}
	slices.Sort(added)
	slices.Sort(removed)

	return added, removed
}

// notify は、食い違いの材料 payload を、有効な管理者に通知する。管理者がいなければ通知しない。
func (c *Checker) notify(ctx context.Context, q *sqlc.Queries, payload map[string]any) error {
	admins, err := q.ListActiveAdminIDs(ctx)
	if err != nil {
		return fmt.Errorf("failed to list the administrators: %w", err)
	}
	if len(admins) == 0 {
		// 宛先を空にすると全員に届くので、管理者がいなければ通知しない。
		return nil
	}
	payload["url"] = systemStatusURL
	err = notification.EmitTo(ctx, c.pool, c.clock, domain.NotificationKindLineupChanged, payload,
		&notification.Audience{UserIDs: admins, ByRule: false})
	if err != nil {
		return fmt.Errorf("failed to notify the lineup change: %w", err)
	}

	return nil
}

// registeredTV は、チューナーサーバーのサービスのうち、衛星のネットワークのテレビのサービスを返す。
func registeredTV(services []*tunerserver.Service) []Known {
	known := make([]Known, 0, len(services))
	for _, service := range services {
		if service == nil || service.Type != serviceTypeTV || service.NetworkID < 0 || service.NetworkID > 0xffff ||
			service.ServiceID < 0 || service.ServiceID > 0xffff {
			continue
		}
		networkID := uint16(service.NetworkID)
		if _, ok := KindOf(networkID); !ok {
			continue
		}
		known = append(known, Known{NetworkID: networkID, ServiceID: uint16(service.ServiceID)})
	}

	return known
}

// fingerprintOf は、サービスの集合を、並び順によらない文字列にする。
func fingerprintOf(known []Known) string {
	keys := make([]string, 0, len(known))
	for _, service := range known {
		keys = append(keys, strconv.Itoa(int(service.NetworkID))+":"+strconv.Itoa(int(service.ServiceID)))
	}
	slices.Sort(keys)

	return strings.Join(keys, ",")
}

// namesOf は、チューナーサーバーのテレビのサービスの名前を、ネットワークとサービスで引けるようにする。
func namesOf(services []*tunerserver.Service) map[Known]string {
	names := map[Known]string{}
	for _, service := range services {
		if service == nil || service.Type != serviceTypeTV || service.Name == "" || service.NetworkID < 0 || service.NetworkID > 0xffff ||
			service.ServiceID < 0 || service.ServiceID > 0xffff {
			continue
		}
		names[Known{NetworkID: uint16(service.NetworkID), ServiceID: uint16(service.ServiceID)}] = service.Name
	}

	return names
}

// serviceLabel は、名前の分からないサービスを「サービス 103」の形で書く。
func serviceLabel(serviceID uint16) string {
	return "サービス " + strconv.Itoa(int(serviceID))
}

// satelliteAddedLabels は、衛星の新しい局を「BS15 のサービス 103」の形で書く (#2034)。
// 放送の NIT には局の名前がないので、中継器とサービスの番号で書く。中継器はチューナーサーバーのチャンネルを探す手がかりになる。
func satelliteAddedLabels(obs *Observation, serviceIDs []uint16) []string {
	transponders := map[uint16]int{}
	for _, stream := range obs.Streams {
		number, ok := Transponder(obs.Kind, stream.FrequencyKHz)
		if !ok {
			continue
		}
		for _, service := range stream.Services {
			if service.ServiceType == serviceTypeTV {
				transponders[service.ServiceID] = number
			}
		}
	}
	labels := make([]string, 0, len(serviceIDs))
	for _, id := range serviceIDs {
		label := serviceLabel(id)
		if number, ok := transponders[id]; ok {
			label = string(obs.Kind) + strconv.Itoa(number) + " の" + label
		}
		labels = append(labels, label)
	}

	return labels
}

// broadcastLabels は、放送の SDT で読んだ局を、名前で書く。名前がなければ番号で書く (#2034)。
func broadcastLabels(services []Service, serviceIDs []uint16) []string {
	names := map[uint16]string{}
	for _, service := range services {
		names[service.ServiceID] = service.Name
	}
	labels := make([]string, 0, len(serviceIDs))
	for _, id := range serviceIDs {
		labels = append(labels, labelOf(names[id], id))
	}

	return labels
}

// registeredLabels は、チューナーサーバーにある局を、チューナーサーバーの名前で書く。名前がなければ番号で書く (#2034)。
func registeredLabels(networkID uint16, serviceIDs []uint16, names map[Known]string) []string {
	labels := make([]string, 0, len(serviceIDs))
	for _, id := range serviceIDs {
		labels = append(labels, labelOf(names[Known{NetworkID: networkID, ServiceID: id}], id))
	}

	return labels
}

// labelOf は、名前 name があれば「名前（サービス 103）」、なければ「サービス 103」と書く。
// 同じ名前の局 (マルチ編成の 101 と 102 など) を見分けられるよう、名前にも番号を添える。
func labelOf(name string, serviceID uint16) string {
	if name == "" {
		return serviceLabel(serviceID)
	}

	return name + "（" + serviceLabel(serviceID) + "）"
}

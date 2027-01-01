package graph

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/domain/tunerserver"
	"github.com/SlashNephy/kotatsu/internal/infra/registry"
	"github.com/SlashNephy/kotatsu/internal/query"
	"github.com/SlashNephy/kotatsu/internal/usecase/tunerstate"
	"github.com/SlashNephy/kotatsu/internal/web/graph/model"
)

const (
	// auditEventType は、AuditEvent の ID に付ける型の名前。
	auditEventType = "AuditEvent"
	// maxAuditEvents は、監査ログを 1 回に返す件数の上限。
	maxAuditEvents = 200
)

// auditCursor は、監査ログのページを送るカーソル。最後に返した記録の日時と ID。
type auditCursor struct {
	OccurredAt time.Time `json:"occurredAt"`
	ID         uuid.UUID `json:"id"`
}

// administer は、ログイン中のユーザーが管理者であることを確認する。読むだけなので、再認証は求めない。
func administer(ctx context.Context) error {
	principal, err := viewer(ctx)
	if err != nil {
		return err
	}
	if !principal.Role.Can(domain.PermissionAdminister) {
		return NewError(CodeForbidden, "only administrators can see this")
	}

	return nil
}

// listAuditEvents は、監査ログを、新しい順に first 件まで返す。
func (r *Resolver) listAuditEvents(ctx context.Context, first int, after *string, filter *model.AuditEventFilter) (*model.AuditEventConnection, error) {
	if err := administer(ctx); err != nil {
		return nil, err
	}
	if first < 1 || first > maxAuditEvents {
		return nil, NewError(CodeBadUserInput, fmt.Sprintf("first must be between 1 and %d", maxAuditEvents))
	}
	// 次のページがあるかを知るため、1 件多く読む。絞り込まない項目は NULL のままにする。
	params := query.SearchAuditEventsParams{
		ActionPrefix: nil, ActorUserID: nil, TargetType: nil, TargetID: nil, Since: nil, Until: nil, BeforeAt: nil, BeforeID: nil,
		MaxCount: int32(first + 1),
	}
	if filter != nil {
		params.ActionPrefix, params.TargetType, params.TargetID = filter.ActionPrefix, filter.TargetType, filter.TargetID
		params.Since, params.Until = filter.Since, filter.Until
		if filter.ActorUserID != nil {
			actorID, err := parseUserID(*filter.ActorUserID)
			if err != nil {
				return nil, err
			}
			params.ActorUserID = &actorID
		}
	}
	if after != nil {
		var cursor auditCursor
		if err := DecodeCursor(*after, &cursor); err != nil {
			return nil, NewError(CodeBadUserInput, "invalid cursor")
		}
		params.BeforeAt, params.BeforeID = &cursor.OccurredAt, &cursor.ID
	}

	rows, err := r.queries.SearchAuditEvents(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("failed to search audit events: %w", err)
	}
	hasNext := len(rows) > first
	rows = rows[:min(len(rows), first)]
	actorIDs := make([]*uuid.UUID, 0, len(rows))
	for i := range rows {
		actorIDs = append(actorIDs, rows[i].ActorUserID)
	}
	byID, err := r.auditActors(ctx, actorIDs)
	if err != nil {
		return nil, err
	}

	edges := make([]*model.AuditEventEdge, 0, len(rows))
	for i := range rows {
		cursor, err := EncodeCursor(auditCursor{OccurredAt: rows[i].OccurredAt, ID: rows[i].ID})
		if err != nil {
			return nil, err
		}
		edges = append(edges, &model.AuditEventEdge{Cursor: cursor, Node: auditEventOf(&rows[i], byID)})
	}
	info := &model.PageInfo{HasNextPage: hasNext, HasPreviousPage: after != nil, StartCursor: nil, EndCursor: nil}
	if len(edges) > 0 {
		info.StartCursor, info.EndCursor = &edges[0].Cursor, &edges[len(edges)-1].Cursor
	}

	return &model.AuditEventConnection{Edges: edges, PageInfo: info}, nil
}

// auditActors は、監査ログの操作者のユーザーを取得する。監査ログは、ユーザーを消しても残すので (設計書 8.5)、
// 見つからないユーザーはマップに入れず、操作者のユーザーを null にする。
func (r *Resolver) auditActors(ctx context.Context, ids []*uuid.UUID) (map[uuid.UUID]*model.User, error) {
	keys := make([]uuid.UUID, 0, len(ids))
	for _, userID := range ids {
		if userID != nil && !slices.Contains(keys, *userID) {
			keys = append(keys, *userID)
		}
	}
	byID := make(map[uuid.UUID]*model.User, len(keys))
	if len(keys) == 0 {
		return byID, nil
	}
	rows, err := r.queries.ListUsersByIDs(ctx, keys)
	if err != nil {
		return nil, fmt.Errorf("failed to list users: %w", err)
	}
	for i := range rows {
		byID[rows[i].ID] = toUser(&rows[i])
	}

	return byID, nil
}

func auditEventOf(row *domain.AuditEvent, byID map[uuid.UUID]*model.User) *model.AuditEvent {
	event := &model.AuditEvent{
		ID:         GlobalID(auditEventType, row.ID.String()),
		OccurredAt: row.OccurredAt,
		Actor:      &model.AuditActor{Type: row.ActorType.String(), User: userOf(byID, row.ActorUserID), Role: row.ActorRole},
		Action:     row.Action,
		TargetType: row.TargetType,
		TargetID:   row.TargetID,
		Summary:    string(row.Summary),
		SourceIP:   nil,
		UserAgent:  row.UserAgent,
		Client:     row.ActorClient,
	}
	if row.SourceIP != nil {
		event.SourceIP = new(row.SourceIP.String())
	}

	return event
}

// tunerServerHealth は、チューナーサーバーにつながっているかどうかを返す (設計書 3.7)。ログイン中の誰でも読める。
func (r *Resolver) tunerServerHealth(ctx context.Context) (*model.TunerServerHealth, error) {
	if _, err := viewer(ctx); err != nil {
		return nil, err
	}
	server, err := r.queries.GetTunerServerStatus(ctx)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return &model.TunerServerHealth{
			Degraded: false, DegradedSince: nil, ClockSkewed: false, ClockSkewMs: nil, BroadcastClockSkewed: false, BroadcastClockSkewMs: nil,
		}, nil
	case err != nil:
		return nil, fmt.Errorf("failed to get the tuner server status: %w", err)
	}
	skewMs, skewed := clockSkew(server.ClockSkewMs)
	broadcastMs, broadcastSkewed := clockSkew(server.BroadcastClockSkewMs)

	return &model.TunerServerHealth{
		Degraded: server.DegradedSince != nil, DegradedSince: server.DegradedSince, ClockSkewed: skewed, ClockSkewMs: skewMs,
		BroadcastClockSkewed: broadcastSkewed, BroadcastClockSkewMs: broadcastMs,
	}, nil
}

// clockSkew は、記録したチューナーサーバーの時計の差と、それが警告する閾値を超えているかどうかを返す (#505)。
// 閾値は、neko がログに警告するもの (tunerstate.DefaultSkewThreshold) と同じにする。
func clockSkew(recorded *int64) (*int, bool) {
	if recorded == nil {
		return nil, false
	}
	skew := time.Duration(*recorded) * time.Millisecond

	return new(int(*recorded)), skew.Abs() > tunerstate.DefaultSkewThreshold
}

// systemStatus は、インスタンス、リース、チューナー、保存先プールの状態を返す。
func (r *Resolver) systemStatus(ctx context.Context) (*model.SystemStatus, error) {
	if err := administer(ctx); err != nil {
		return nil, err
	}
	q := r.queries
	now := r.clock.Now()
	status := &model.SystemStatus{
		Instances: []*model.Instance{}, Leases: []*model.Lease{}, TunerServer: nil, Tuners: []*model.Tuner{}, Pools: []*model.StoragePool{},
		RecordingFailures: []*model.RecordingFailureCount{},
	}

	instances, err := q.ListInstances(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list instances: %w", err)
	}
	for _, row := range instances {
		status.Instances = append(status.Instances, &model.Instance{
			InstanceID: row.ID.String(), Role: row.Role, Address: row.Address, StartedAt: row.StartedAt, HeartbeatAt: row.HeartbeatAt,
			Alive: row.HeartbeatAt.After(now.Add(-registry.AliveTTL)),
		})
	}
	leases, err := q.ListLeases(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list leases: %w", err)
	}
	for _, row := range leases {
		status.Leases = append(status.Leases, &model.Lease{
			Name: row.Name, HolderInstanceID: row.Holder.String(), Generation: int(row.Generation),
			AcquiredAt: row.AcquiredAt, ExpiresAt: row.ExpiresAt, Valid: row.ExpiresAt.After(now),
		})
	}

	server, err := q.GetTunerServerStatus(ctx)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return nil, fmt.Errorf("failed to get the tuner server status: %w", err)
	default:
		skewMs, skewed := clockSkew(server.ClockSkewMs)
		broadcastMs, broadcastSkewed := clockSkew(server.BroadcastClockSkewMs)
		status.TunerServer = &model.TunerServerStatus{
			Degraded: server.DegradedSince != nil, DegradedSince: server.DegradedSince, LastError: server.LastError,
			ClockSkewMs: skewMs, ClockSkewed: skewed, ClockSkewThresholdMs: int(tunerstate.DefaultSkewThreshold.Milliseconds()),
			CheckedAt: server.CheckedAt, BroadcastClockSkewMs: broadcastMs, BroadcastClockSkewed: broadcastSkewed,
			BroadcastClockCheckedAt: server.BroadcastClockCheckedAt,
			Kind:                    tunerServerKind(server.ServerKind),
			Version:                 versionOf(server.ServerVersion),
		}
	}
	tuners, err := q.ListTuners(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list tuners: %w", err)
	}
	for _, row := range tuners {
		status.Tuners = append(status.Tuners, &model.Tuner{
			Index: int(row.TunerIndex), Name: row.Name, Types: row.Types, Available: row.IsAvailable, Remote: row.IsRemote, Fault: row.IsFault,
		})
	}
	pools, err := r.storagePools(ctx)
	if err != nil {
		return nil, err
	}
	status.Pools = pools
	if status.RecordingFailures, err = r.recordingFailureCounts(ctx); err != nil {
		return nil, err
	}

	return status, nil
}

// storagePoolNames は、保存先プールの名前 (ID) を昇順に返す。このインスタンスにマウントしたプールと、設定を保存したプールを合わせる。
// ロールを分けた構成で、このインスタンスがマウントしていないプールも選べるようにするためである。
func (r *Resolver) storagePoolNames(ctx context.Context) ([]string, error) {
	if _, err := viewer(ctx); err != nil {
		return nil, err
	}
	rows, err := r.queries.ListStoragePools(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list storage pools: %w", err)
	}
	ids := map[string]bool{}
	for id := range r.pools {
		ids[id] = true
	}
	for _, row := range rows {
		ids[row.ID] = true
	}

	// プールがなくても、null ではなく空の一覧を返す。
	sorted := slices.AppendSeq(make([]string, 0, len(ids)), maps.Keys(ids))
	slices.Sort(sorted)

	return sorted, nil
}

// storagePools は、このインスタンスにマウントされた保存先プールを、設定と空き容量と一緒に返す。
func (r *Resolver) storagePools(ctx context.Context) ([]*model.StoragePool, error) {
	rows, err := r.queries.ListStoragePools(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list storage pools: %w", err)
	}
	settings := make(map[string]*domain.StoragePool, len(rows))
	for i := range rows {
		settings[rows[i].ID] = &rows[i]
	}
	pools := make([]*model.StoragePool, 0, len(r.pools))
	for _, id := range slices.Sorted(maps.Keys(r.pools)) {
		pools = append(pools, r.storagePoolOf(id, settings[id]))
	}

	return pools, nil
}

// storagePoolOf は、保存先プールを GraphQL の形にする。設定がなければ、優先順位 0、容量の閾値 0、消す順は古い順とする。
func (r *Resolver) storagePoolOf(id string, setting *domain.StoragePool) *model.StoragePool {
	pool := &model.StoragePool{ID: id, Path: r.pools[id], Priority: 0, MinFreeBytes: 0, DeletionOrder: domain.DeletionOrderOldestFirst, FreeBytes: nil, TotalBytes: nil}
	if setting != nil {
		pool.Priority, pool.MinFreeBytes, pool.DeletionOrder = int(setting.Priority), setting.MinFreeBytes, setting.DeletionOrder
	}
	if free, err := r.freeSpace(r.pools[id]); err == nil {
		pool.FreeBytes = new(int64(min(free, math.MaxInt64)))
	}
	if total, err := r.totalSpace(r.pools[id]); err == nil {
		pool.TotalBytes = new(int64(min(total, math.MaxInt64)))
	}

	return pool
}

// recordingFailureCounts は、理由ごとの、録画の失敗の累計を返す (設計書 5.5)。
func (r *Resolver) recordingFailureCounts(ctx context.Context) ([]*model.RecordingFailureCount, error) {
	rows, err := r.queries.ListRecordingFailureCounts(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list the recording failure counts: %w", err)
	}
	counts := make([]*model.RecordingFailureCount, 0, len(rows))
	for _, row := range rows {
		counts = append(counts, &model.RecordingFailureCount{
			Reason: row.Reason, Count: row.Count, LastFailedAt: row.LastFailedAt, ResetAt: row.ResetAt,
		})
	}

	return counts, nil
}

// resetRecordingFailureCounts は、理由 reasons の、録画の失敗の累計を 0 に戻し、戻した後の累計を返す (#1035)。
func (r *Resolver) resetRecordingFailureCounts(ctx context.Context, reasons []domain.RecordingFailureReason) ([]*model.RecordingFailureCount, error) {
	_, actor, err := r.administratorActor(ctx, "only administrators can reset the recording failure counts")
	if err != nil {
		return nil, err
	}
	stored := make([]string, 0, len(reasons))
	for _, reason := range reasons {
		stored = append(stored, reason.String())
	}
	if err := r.settings.ResetRecordingFailureCounts(ctx, r.db, actor, stored); err != nil {
		return nil, settingsError(err)
	}

	return r.recordingFailureCounts(ctx)
}

// tunerServerKind は、DB に記録したチューナーサーバーの種類を返す (#1538)。記録がないか、知らない種類なら nil を返す。
// 知らない種類は、新しいバージョンが書いた値を古いバージョンが読んだときに起きうる。
func tunerServerKind(value *string) *tunerserver.Kind {
	if value == nil {
		return nil
	}
	kind, err := tunerserver.ParseKind(*value)
	if err != nil {
		return nil
	}

	return &kind
}

// versionOf は、DB に記録したチューナーサーバーのバージョンを返す。記録がないか、名乗らなかった (空) なら nil を返す。
func versionOf(value *string) *string {
	if value == nil {
		return nil
	}

	return nonEmpty(*value)
}

package domain

import (
	"net/netip"
	"time"
	"uuid"
)

// User は、ユーザー。
type User struct {
	ID           uuid.UUID
	Username     string
	DisplayName  string
	Role         Role
	PasswordHash *string
	DisabledAt   *time.Time
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// AuditEvent は、監査ログの 1 件。要約は JSON のまま持つ。
type AuditEvent struct {
	ID          uuid.UUID
	OccurredAt  time.Time
	ActorType   AuditActorType
	ActorUserID *uuid.UUID
	ActorRole   *string
	Action      string
	TargetType  string
	TargetID    *string
	Summary     []byte
	SourceIP    *netip.Addr
	UserAgent   *string
	ActorClient *string
}

// TunerServerStatus は、チューナーサーバーの状態。
type TunerServerStatus struct {
	DegradedSince *time.Time
	LastError     string
	ClockSkewMs   *int64
	CheckedAt     time.Time
	// BroadcastClockSkewMs と BroadcastClockCheckedAt は、録画している TS の TOT で計測した、放送の時刻と OS の時計の差と、
	// 計測した日時 (#1309)。まだ計測していなければ nil。
	BroadcastClockSkewMs    *int64
	BroadcastClockCheckedAt *time.Time
	// ServerKind と ServerVersion は、チューナーサーバーの種類 (tunerserver.Kind の値) とバージョン (#1538)。まだ分からなければ nil。
	ServerKind    *string
	ServerVersion *string
}

// StoragePool は、保存先プールの設定と状態。
type StoragePool struct {
	ID           string
	Priority     int32
	MinFreeBytes int64
	LowSince     *time.Time
	UpdatedAt    time.Time
	// TotalBytes、FreeBytes、MeasuredAt は、容量の管理が最後に計測した容量と空き容量と、計測した日時 (#957)。計測していなければ nil。
	TotalBytes *int64
	FreeBytes  *int64
	MeasuredAt *time.Time
	// UnfreedBytes、UnfreedCountedBytes、UnfreedAt、UnfreedFreeBytes は、録画を消しても空きが増えなかった記録 (設計書 6.1)。
	UnfreedBytes        int64
	UnfreedCountedBytes int64
	UnfreedAt           *time.Time
	UnfreedFreeBytes    *int64
	// DeletionPausedAt は、消しても空きが増えないので、古い録画の自動削除を止めた日時。止めていなければ nil。
	DeletionPausedAt *time.Time
	// DeletionOrder は、空き容量が閾値を下回ったときに、録画を消す順 (#3274)。
	DeletionOrder DeletionOrder
}

// RecordingFailureCount は、理由ごとの、録画の失敗の累計 (設計書 5.5)。
type RecordingFailureCount struct {
	Reason       RecordingFailureReason
	Count        int64
	LastFailedAt *time.Time
	// ResetAt は、管理者が累計を 0 に戻した日時 (#1035)。戻していなければ nil。
	ResetAt *time.Time
}

// Instance は、動いているロールのインスタンス。
type Instance struct {
	ID          uuid.UUID
	Role        string
	Address     string
	StartedAt   time.Time
	HeartbeatAt time.Time
}

// Lease は、リーダー選出のリース。
type Lease struct {
	Name       string
	Holder     uuid.UUID
	Generation int64
	AcquiredAt time.Time
	RenewedAt  time.Time
	ExpiresAt  time.Time
}

// Tuner は、チューナーの構成と状態。
type Tuner struct {
	TunerIndex  int64
	Name        string
	Types       []string
	IsAvailable bool
	IsRemote    bool
	IsFault     bool
}

// JobProgress は、動いている録画の後処理のジョブの進み具合 (#1511)。
type JobProgress struct {
	JobID   int64
	Attempt int32
	Ratio   float64
	// RemainingMs は、残り時間 (ミリ秒)。nil なら不明。
	RemainingMs *int64
	UpdatedAt   time.Time
}

package domain

import (
	"slices"
	"time"
	"uuid"
)

// Recording は、録画。
type Recording struct {
	ID            uuid.UUID
	APIID         int64
	ReservationID *uuid.UUID
	ServiceID     int64
	EventID       *int64
	Name          string
	// ReservedName は、録画を始めたときの予約の、予約を作ったときの番組名 (#2908)。分からなければ nil。
	ReservedName *string
	Description  string
	// Extended は、番組の詳細を、番組表の JSON (見出しから本文への対応) のまま持つ (#1646)。
	Extended []byte
	// NameNormalized と DescriptionNormalized は、NFKC で正規化した番組名と概要 (設計書 3.5)。録画の検索に使う。
	// カラムを知らない古いバイナリが書いた録画では nil。
	NameNormalized        *string
	DescriptionNormalized *string
	// Series は、番組名から読んだシリーズ名 (設計書 4.4、#3273)。読めない番組名では空、カラムを知らない古いバイナリが書いた録画では nil。
	Series        *string
	StartAt       time.Time
	EndAt         time.Time
	State         RecordingState
	FailureReason *RecordingFailureReason
	// FailureDetail は、失敗した理由に至った、最後のエラーの本文 (#1467)。管理者にだけ見せる。
	FailureDetail *string
	Protected     bool
	Drops         int64
	Errors        int64
	Scrambled     int64
	// JudgedDrops は、録画の状態と重複の回避の判定に使う、判定対象のドロップ。映像と音声の PID のドロップだけを数える (設計書 5.3)。
	JudgedDrops int64
	// ScrambledRatio は、ES の PID だけで出した、スクランブルされていたパケットの割合 (#1517)。判定しなかった録画では nil。
	ScrambledRatio *float64
	// ScrambleWarning は、スクランブルされたまま録れたという警告のマーク (設計書 5.5)。状態とは別に持つ。
	ScrambleWarning bool
	Gaps            []byte
	// StreamStructure は、録画した TS のストリームの構成の JSON (ts.StreamStructure、#2790)。記録する前に録った録画と、読めなかった録画では nil。
	StreamStructure    []byte
	Audios             []byte
	VideoResolution    *string
	Genres             []byte
	RuleID             *uuid.UUID
	RuleName           *string
	ProgramLost        bool
	BroadcastStartedAt *time.Time
	BroadcastEndedAt   *time.Time
	// OvertimeUntil は、延長や繰り下げで、予定の終わりを過ぎても録っているときの、今決まっている録画の終わり (設計書 5.1、5.4)。
	OvertimeUntil *time.Time
	// ExtensionLimitAt は、延長の上限 (設計書 5.1、#3317)。時刻予約の録画と、記録する前に始めた録画では nil。
	ExtensionLimitAt *time.Time
	// WaitedForBroadcast は、番組が遅れて始まったので、前の番組の TS を消し、放送中になるまで待ってから書き始めたかどうか (#1046)。
	WaitedForBroadcast bool
	NotBroadcast       bool
	AiredEventID       *int64
	RecordedFrom       time.Time
	RecordedUntil      *time.Time
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

// CutOffAt は、番組の終わりが延長の上限より後ろへ動いたか延びて、上限で止めた録画なら、その上限の時刻を返す (設計書 5.5、#3397)。
// ほかの録画では nil。録画を終えるときの判定 (GetRecordingCutOff) と同じ条件で、終えた後の記録から決める。
func (r *Recording) CutOffAt() *time.Time {
	if r.State != RecordingStatePartial || r.ExtensionLimitAt == nil || r.RecordedUntil == nil {
		return nil
	}
	if !r.EndAt.After(*r.ExtensionLimitAt) || r.RecordedUntil.Before(*r.ExtensionLimitAt) {
		return nil
	}

	return r.ExtensionLimitAt
}

// RecordingLiveStats は、録画中の録画の、書いているセグメントの様子 (#829)。mikan が 10 秒ごとに書く。
type RecordingLiveStats struct {
	RecordingID uuid.UUID
	Bytes       int64
	Drops       int64
	Errors      int64
	Scrambled   int64
	// Bitrate は、直前の間隔で書いたビットレート (bps)。
	Bitrate   int64
	UpdatedAt time.Time
}

// RecordingFile は、録画に属するファイル (セグメントとその他のファイル)。
type RecordingFile struct {
	ID          uuid.UUID
	RecordingID uuid.UUID
	Kind        string
	PoolID      string
	Path        string
	Size        int64
	StartedAt   time.Time
	EndedAt     *time.Time
	PIDStats    []byte
	// Video は、セグメントの映像から読んだ映像の形式の JSON (#1310)。読めなければ nil。
	Video []byte
	// TunerIndex と TunerName は、セグメントを書いたストリームを受信していたチューナー (#1467)。見つけられなければ nil。
	TunerIndex *int64
	TunerName  *string
	// TranscodeFrameRate は、Kotatsu が録画を変換した MP4 のフレームレート (#1509)。ほかのファイルと、記録する前に変換した MP4 では nil。
	TranscodeFrameRate *int32
	// External は、Kotatsu が書いていない、プールにあった TS をインポートしたファイルかどうか (#1734)。録画を消しても残す。
	External  bool
	CreatedAt time.Time
}

// RecordingTag は、録画に付いたタグ。Recordings は、タグの付いた録画の数。
type RecordingTag struct {
	RecordingID uuid.UUID
	ID          uuid.UUID
	Name        string
	Recordings  int64
}

// Tag は、タグ。Recordings は、タグの付いた録画の数。
type Tag struct {
	ID         uuid.UUID
	Name       string
	Recordings int64
}

// APIRecording は、EPGStation 互換 API が返す録画。
type APIRecording struct {
	APIID          int64
	ID             uuid.UUID
	ServiceID      int64
	Name           string
	Description    string
	StartAt        time.Time
	EndAt          time.Time
	Genres         []byte
	State          RecordingState
	Protected      bool
	Extended       []byte
	Size           int64
	ImageSegmentID uuid.UUID
}

// PlayerSettings は、ユーザーのプレイヤーの設定。コメントと字幕の設定は JSON のまま持つ。
type PlayerSettings struct {
	JikkyoEnabled   bool
	CommentSources  []string
	CaptionsEnabled bool
	CommentSettings []byte
	CaptionSettings []byte
	// Preferences は、端末をまたいで同期する画面の設定 (#1862)。キーから文字列への対応の JSON。
	Preferences []byte
}

// ContinueWatching は、続きから見る録画。
type ContinueWatching struct {
	Recording Recording
	// WatchedAt は、再生位置を最後に保存した時刻。ライブラリのファイルと混ぜて並べるのに使う (#2297)。
	WatchedAt time.Time
}

// ContinueWatchingFile は、続きから見るライブラリのファイル (#2297)。ファイルは DB に行を持たないので、保存した再生位置の記録から作る。
type ContinueWatchingFile struct {
	// FileID は、ファイルの ID (ライブラリの名前、パス、大きさ、更新日時から作ったもの)。
	FileID string
	// Library と Path は、ファイルのあるライブラリの名前と、ライブラリの中のパス。
	Library string
	Path    string
	Name    string
	// PositionMs は、保存した再生位置 (ミリ秒)。
	PositionMs int64
	// DurationMs は、保存したときのファイルの再生の長さ (ミリ秒)。分からなければ nil。
	DurationMs *int64
	// WatchedAt は、再生位置を最後に保存した時刻。
	WatchedAt time.Time
}

// WatchProgress は、ユーザーが録画を見た位置。
type WatchProgress struct {
	UserID      uuid.UUID
	RecordingID uuid.UUID
	PositionMs  int64
	UpdatedAt   time.Time
}

// JikkyoAccess は、実況を使えるかどうかを決める、全体の設定とユーザーの設定 (設計書 7.4)。
type JikkyoAccess struct {
	// SystemEnabled は、管理者が全体の設定で実況を有効にしたかどうか。
	SystemEnabled bool
	// UserEnabled は、ユーザーが実況を有効にしたかどうか。
	UserEnabled bool
}

// Allowed は、外部と通信してよいかどうかを返す。全体の設定とユーザーの設定の両方で有効なときだけ true にする。
func (a JikkyoAccess) Allowed() bool {
	return a.SystemEnabled && a.UserEnabled
}

// CommentSourceNXJikkyo は、NX-Jikkyo (ライブのコメントと過去ログ) のコメントのソース (#1405、設計書 7.4)。
const CommentSourceNXJikkyo = "nx_jikkyo"

// CommentSourceNicolog は、NICOLOG (ニコニコ生放送の上映会のコメント) のソース (#1363、設計書 7.4)。
const CommentSourceNicolog = "nicolog"

// CommentSourceAccess は、コメントのソースごとに、使えるかどうかを決める全体の設定とユーザーの設定 (#1405)。
type CommentSourceAccess struct {
	// System は、管理者が全体の設定でオプトインしたソース。
	System []string
	// User は、ユーザーがオプトインしたソース。
	User []string
}

// For は、ソース source を使えるかどうかを返す。
func (a CommentSourceAccess) For(source string) JikkyoAccess {
	return JikkyoAccess{SystemEnabled: slices.Contains(a.System, source), UserEnabled: slices.Contains(a.User, source)}
}

// RecordingJikkyoSource は、録画の実況のコメントを取得するための、録画したサービスと時刻。
type RecordingJikkyoSource struct {
	RecordedFrom  time.Time
	RecordedUntil *time.Time
	NetworkID     int64
	Sid           int64
}

// OtherAnimeBroadcast は、録画と同じエピソードの、別の放送 (#1361)。StartAt と EndAt は、実際の放送の時間帯。
type OtherAnimeBroadcast struct {
	PID             int32
	StartAt         time.Time
	EndAt           time.Time
	JikkyoChannelID int32
}

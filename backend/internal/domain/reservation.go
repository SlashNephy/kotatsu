package domain

import (
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"path"
	"strings"
	"time"
	"unicode/utf8"
	"uuid"
)

//go:generate go tool go-enum --values --nocomments --sql

// ReservationKind は予約の種類。
//
// ENUM(
// program // 番組予約。番組の放送時間の変更とイベントリレーに追従する。
// time // 時刻予約。サービスと開始と終了の時刻を指定し、番組の変更には追従しない。
// rule // ルール予約。ルールの照合が作る (#19)。
// )
type ReservationKind string

var (
	// ErrReservationNotFound は、予約がないことを表す。
	ErrReservationNotFound = errors.New("reservation not found")
	// ErrInvalidReservation は、予約の内容が正しくないことを表す。
	ErrInvalidReservation = errors.New("invalid reservation")
)

// Reservation は予約。番組予約とルール予約は、作ったときの番組情報のコピーを持つ。
type Reservation struct {
	ID        uuid.UUID
	Kind      ReservationKind
	ServiceID int64
	// EventID は番組の eventId。時刻予約では nil。
	EventID     *int64
	StartAt     time.Time
	EndAt       time.Time
	Name        string
	Description string
	// Extended と Genres は、番組の詳細とジャンルを、EPG の JSON のまま持つ。
	Extended json.RawMessage
	Genres   json.RawMessage
	Enabled  bool
	// DisabledReason は、Kotatsu が予約を無効にした理由 (#1500)。人が無効にした予約と、有効な予約では空。
	DisabledReason ReservationDisabledReason
	// DisabledServiceID は、DisabledReason が ReservationDisabledReasonRecordedEpisode のときの、先に同じエピソードを録った録画のサービス。分からなければ nil。
	DisabledServiceID *int64
	FollowEventRelay  bool
	// Overrides は、この予約の録画設定の上書き。
	Overrides *RecordingOverrides
	// RelayedFrom は、リレー予約の、リレー元の予約。リレー予約でなければ nil。
	RelayedFrom *uuid.UUID
	// Assignment は、neko が計算したチューナーの割り当ての結果 (設計書 4.5)。
	Assignment *Assignment
	CreatedAt  time.Time
	CreatedBy  *uuid.UUID
	UpdatedAt  time.Time
	UpdatedBy  *uuid.UUID
}

// ReservationDisabledReason は、Kotatsu が予約を無効にした理由 (#1500)。人が無効にした予約 (#1504) と見分ける。
//
// ENUM(
// recorded_episode // ルール予約の録画の録り始めに、EIT[p/f] で同じエピソードを録画済みと分かったので、録画をやめたこと。
// )
type ReservationDisabledReason string

// AssignmentState は、予約のチューナーの割り当ての状態 (設計書 4.5)。割り当ての計算 (assign) は、pending のほかを返す。
//
// ENUM(
// pending // まだ割り当てを計算していないこと。
// OK = ok // 全編を録画できる見込みであること。
// partial // 本編の一部が欠ける見込みであること。
// conflict // チューナーが足りないこと。録画は優先度 1 で試み、チューナーが空いていれば録る。
// )
type AssignmentState string

// Assignment は、予約のチューナーの割り当ての結果。
type Assignment struct {
	State AssignmentState
	// Tuner は割り当てたチューナーの番号。割り当てていなければ nil。
	Tuner *int64
	// PlannedStartAt と PlannedEndAt は、マージンを削った後の録画する予定の時刻。割り当てていなければ nil。
	PlannedStartAt *time.Time
	PlannedEndAt   *time.Time
	// Peers は、チューナーを取り合っている相手の予約 (#1502、設計書 4.5)。競合か一部のみの予約にだけ入り、録画する予定の始まりの早い順に並ぶ。
	Peers []uuid.UUID
}

// Settings は、全体の既定値 defaults に、この予約の上書きを重ねた録画設定を返す。
func (r *Reservation) Settings(defaults *RecordingSettings) *RecordingSettings {
	return defaults.Resolve(r.Overrides)
}

// ProgramKey は番組の識別子 (サービスと eventId の組)。
type ProgramKey struct {
	ServiceID int64
	EventID   int64
}

const (
	// DefaultMarginSeconds は、録画の開始と終了のマージンの既定値 (設計書 付録 A の初期値)。
	DefaultMarginSeconds = 15
	// DefaultFileNameTemplate は、ファイル名のテンプレートの既定値。設計書に定めはないので、日時、サービス名、番組名を並べる。
	DefaultFileNameTemplate = `{{.StartAt.Format "2006-01-02 1504"}} {{.ServiceName}} {{.Name}}`
	// DefaultPriority は、予約の優先度の既定値。設計書に定めはないので 0 にする。
	// チューナーの割り当て (設計書 4.5) では、優先度の高い予約から順に割り当てる。
	DefaultPriority = 0
)

// RecordingSettings は、録画設定の全項目 (設計書 4.7)。全体の既定値に、ルールや予約の上書きを重ねて求める。
type RecordingSettings struct {
	// PoolID は保存先プール。空なら、推定サイズが収まるプールを kago が選ぶ (設計書 5.6)。
	PoolID string
	// FileNameTemplate は、ファイル名の text/template。データは FileNameData。
	FileNameTemplate string
	// StartMarginSeconds と EndMarginSeconds は、番組の前後に足して録画する秒数。
	StartMarginSeconds int
	EndMarginSeconds   int
	// Priority は予約の優先度。チューナーが足りないときは、高い予約から割り当てる。
	Priority int
	// JoinSegments は、引き継ぎや再起動で分かれた録画ファイルを、録画が終わったら 1 つにつなぐかどうか (設計書 5.4)。
	JoinSegments bool
	// DetectCM は、録画が終わったら、CM とみなす区間を見分けるかどうか (設計書 6.1)。既定では見分けない。
	DetectCM bool
	// GenerateCaptions は、録画が終わったら、音声から字幕を自動生成するかどうか (設計書 6.1、#1682)。既定では生成しない。
	GenerateCaptions bool
	// TranscodePreset は、録画が終わったら、録画を変換して MP4 を足すときの画質 (TranscodePresets のどれか、#1253)。
	// 空なら変換しない。既定では変換しない。
	TranscodePreset string
	// TranscodeFrameRate は、録画を変換するときに出すフレームレート (TranscodeFrameRates のどれか、#1509)。
	TranscodeFrameRate string
	// CMDetector は、CM の区間の見分け方 (CMDetectors のどれか、#1505)。空なら、見分けるときの全体の設定 (設計書 6.1) に従う。
	CMDetector string
}

const (
	// CMDetectorFFmpeg は、無音とシーンの切り替わりで CM の区間を見分けること。
	CMDetectorFFmpeg = "ffmpeg"
	// CMDetectorLogo は、局ロゴが出ているかで CM の区間を見分けること (高精度、#1505)。
	CMDetectorLogo = "logo"
)

// CMDetectors は、予約とルールで選べる、CM の区間の見分け方を返す (#1505)。
func CMDetectors() []string {
	return []string{CMDetectorFFmpeg, CMDetectorLogo}
}

// TranscodePresets は、録画を終えた後の変換 (#1253) で選べる画質を返す。kyusu の画質のプリセットのうち、
// 30fps の H.264 と HEVC に限る。映像を変換しないものは、ファイルに残す意味が薄いので除く。フィールドごとに 1 フレームにするもの
// (1080p60、720p60) は、画質ではなく、出すフレームレート (TranscodeFrameRate、#1509) で選ぶので除く。
func TranscodePresets() []string {
	return []string{"1080p", "720p", "540p", "360p", "1080p-hevc", "720p-hevc", "540p-hevc", "360p-hevc"}
}

// TranscodedPath は、録画の最初のセグメントのパス segment から、画質 preset で変換した MP4 のパスを作る。拡張子を、画質と .mp4 に変える。
// 例: anime/foo.m2ts → anime/foo.720p.mp4
//
// 名前が maxNameBytes を超えるときは、拡張子の前を切り詰める。切り詰めて同じ名前になる録画 (末尾の連番だけが違うものなど) を
// 見分けられるように、元の名前から求めた値を足す。同じ segment と preset からは、いつも同じパスを作る。
func TranscodedPath(segment, preset string) string {
	dir, name := path.Split(segment)
	base, suffix := strings.TrimSuffix(name, path.Ext(name)), "."+preset+".mp4"
	if len(base)+len(suffix) > maxNameBytes {
		hash := fnv.New32a()
		_, _ = hash.Write([]byte(base))
		suffix = fmt.Sprintf("~%08x%s", hash.Sum32(), suffix)
		cut := max(maxNameBytes-len(suffix), 0)
		for cut > 0 && !utf8.RuneStart(base[cut]) {
			cut--
		}
		base = base[:cut]
	}

	return dir + base + suffix
}

// maxNameBytes は、多くのファイルシステムでの、名前 1 つあたりの長さの上限。
const maxNameBytes = 255

const (
	// TranscodeFrameRateAuto は、録画の映像から 24p 系、30p、60i を計測し、出すフレームレート (30 fps か 60 fps) を選ぶこと (#1509)。
	TranscodeFrameRateAuto = "auto"
	// TranscodeFrameRate30 は、インターレースをフレームごとに解除し、30 fps で出すこと。
	TranscodeFrameRate30 = "30"
	// TranscodeFrameRate60 は、インターレースをフィールドごとに 1 フレームにして、60 fps で出すこと。
	TranscodeFrameRate60 = "60"
	// DefaultTranscodeFrameRate は、出すフレームレートの既定値。素材に合わせて選び、無駄を省きつつ実写の動きを保つ。
	DefaultTranscodeFrameRate = TranscodeFrameRateAuto
)

// TranscodeFrameRates は、録画を変換するときに選べる、出すフレームレートを返す (#1509)。
func TranscodeFrameRates() []string {
	return []string{TranscodeFrameRateAuto, TranscodeFrameRate30, TranscodeFrameRate60}
}

// DefaultRecordingSettings は、Go の既定値を返す。
// 画面で変えた全体の既定値 (設計書 11.2) は、settings パッケージが、この値に重ねて返す。
func DefaultRecordingSettings() *RecordingSettings {
	return &RecordingSettings{
		PoolID:             "",
		FileNameTemplate:   DefaultFileNameTemplate,
		StartMarginSeconds: DefaultMarginSeconds,
		EndMarginSeconds:   DefaultMarginSeconds,
		Priority:           DefaultPriority,
		JoinSegments:       true,
		DetectCM:           false,
		GenerateCaptions:   false,
		TranscodePreset:    "",
		TranscodeFrameRate: DefaultTranscodeFrameRate,
		CMDetector:         "",
	}
}

// RecordingOverrides は、ルールや予約ごとの録画設定の上書き。nil の項目は上書きしない。
type RecordingOverrides struct {
	PoolID             *string `json:"poolId,omitempty"`
	FileNameTemplate   *string `json:"fileNameTemplate,omitempty"`
	StartMarginSeconds *int    `json:"startMarginSeconds,omitempty"`
	EndMarginSeconds   *int    `json:"endMarginSeconds,omitempty"`
	Priority           *int    `json:"priority,omitempty"`
	JoinSegments       *bool   `json:"joinSegments,omitempty"`
	DetectCM           *bool   `json:"detectCm,omitempty"`
	GenerateCaptions   *bool   `json:"generateCaptions,omitempty"`
	// TranscodePreset は、空の文字列なら「変換しない」で上書きする。nil なら上書きしない。
	TranscodePreset *string `json:"transcodePreset,omitempty"`
	// TranscodeFrameRate は、出すフレームレート (TranscodeFrameRates のどれか)。nil なら上書きしない。
	TranscodeFrameRate *string `json:"transcodeFrameRate,omitempty"`
	// CMDetector は、CM の区間の見分け方 (CMDetectors のどれか、#1505)。nil なら上書きしない。
	CMDetector *string `json:"cmDetector,omitempty"`
}

// Resolve は、base に o の上書きを重ねた設定を返す。o は nil でもよい。
func (s *RecordingSettings) Resolve(o *RecordingOverrides) *RecordingSettings {
	resolved := *s
	if o == nil {
		return &resolved
	}
	if o.PoolID != nil {
		resolved.PoolID = *o.PoolID
	}
	if o.FileNameTemplate != nil {
		resolved.FileNameTemplate = *o.FileNameTemplate
	}
	if o.StartMarginSeconds != nil {
		resolved.StartMarginSeconds = *o.StartMarginSeconds
	}
	if o.EndMarginSeconds != nil {
		resolved.EndMarginSeconds = *o.EndMarginSeconds
	}
	if o.Priority != nil {
		resolved.Priority = *o.Priority
	}
	if o.JoinSegments != nil {
		resolved.JoinSegments = *o.JoinSegments
	}
	if o.DetectCM != nil {
		resolved.DetectCM = *o.DetectCM
	}
	if o.GenerateCaptions != nil {
		resolved.GenerateCaptions = *o.GenerateCaptions
	}
	if o.TranscodePreset != nil {
		resolved.TranscodePreset = *o.TranscodePreset
	}
	if o.TranscodeFrameRate != nil {
		resolved.TranscodeFrameRate = *o.TranscodeFrameRate
	}
	if o.CMDetector != nil {
		resolved.CMDetector = *o.CMDetector
	}

	return &resolved
}

// MergeOverrides は、JSONB に保存した上書き base に、上書き top を重ねた上書きを返す。両方にある項目は top の値を取る。
// top の null の項目は上書きしないものとみなし、base の値を残す。
// ローリング更新の間に新しいバイナリが足した項目を消さないよう、型を通さずに JSON のオブジェクトのまま重ね、知らない項目も残す。
func MergeOverrides(base, top []byte) ([]byte, error) {
	merged, err := decodeOverridesObject(base)
	if err != nil {
		return nil, err
	}
	overlay, err := decodeOverridesObject(top)
	if err != nil {
		return nil, err
	}
	for key, value := range overlay {
		if string(value) == "null" {
			continue
		}
		merged[key] = value
	}
	b, err := json.Marshal(merged)
	if err != nil {
		return nil, fmt.Errorf("failed to encode recording settings: %w", err)
	}

	return b, nil
}

// decodeOverridesObject は、上書きを JSON のオブジェクトとして読む。JSON の null は nil の map になるので、オブジェクトでないものとして誤りにする。
func decodeOverridesObject(b []byte) (map[string]json.RawMessage, error) {
	var o map[string]json.RawMessage
	if err := json.Unmarshal(b, &o); err != nil {
		return nil, fmt.Errorf("failed to decode recording settings: %w", err)
	}
	if o == nil {
		return nil, errors.New("failed to decode recording settings: not a JSON object")
	}

	return o, nil
}

// DecodeOverrides は、JSONB に保存した上書きを読む。
// ローリング更新の間は、新しいバイナリが足した項目を古いバイナリが読むことがあるので、知らない項目は無視する。
func DecodeOverrides(b []byte) (*RecordingOverrides, error) {
	o := new(RecordingOverrides)
	if err := json.Unmarshal(b, o); err != nil {
		return nil, fmt.Errorf("failed to decode recording settings: %w", err)
	}

	return o, nil
}

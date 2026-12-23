package settings_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/domain/jobwindow"
	"github.com/SlashNephy/kotatsu/internal/usecase/settings"
)

// TestValidateChanges は、DB に触れる前の検証が、範囲の端の値を受け付け、範囲の外の値を拒むことを確認する。
func TestValidateChanges(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		changes *settings.Changes
		wantErr bool
	}{
		{name: "nil", changes: nil, wantErr: true},
		{name: "何も変えない", changes: new(settings.Changes)},
		{name: "録画設定の既定値では、見分け方を変えられない", changes: &settings.Changes{Recording: &domain.RecordingOverrides{CMDetector: new(settings.CMDetectorLogo)}}, wantErr: true},
		{name: "録画設定の既定値のほかの項目", changes: &settings.Changes{Recording: &domain.RecordingOverrides{DetectCM: new(true)}}},
		{name: "過去の番組は無期限 (0 日) にできる", changes: &settings.Changes{ArchiveRetentionDays: new(0)}},
		{name: "過去の番組は 3650 日まで", changes: &settings.Changes{ArchiveRetentionDays: new(3650)}},
		{name: "過去の番組が負", changes: &settings.Changes{ArchiveRetentionDays: new(-1)}, wantErr: true},
		{name: "過去の番組が 3650 日を超える", changes: &settings.Changes{ArchiveRetentionDays: new(3651)}, wantErr: true},
		{name: "通知が 3650 日を超える", changes: &settings.Changes{NotificationRetentionDays: new(3651)}, wantErr: true},
		{name: "再生位置が 3650 日を超える", changes: &settings.Changes{WatchProgressRetentionDays: new(3651)}, wantErr: true},
		{name: "外部との通信の記録は 1 日から", changes: &settings.Changes{NetworkActivityRetentionDays: new(1)}},
		{name: "外部との通信の記録は無期限 (0 日) にできない", changes: &settings.Changes{NetworkActivityRetentionDays: new(0)}, wantErr: true},
		{name: "タイムシフトの保持時間の下限", changes: &settings.Changes{TimeshiftWhileWatchingRetentionSeconds: new(600)}},
		{name: "タイムシフトの保持時間が下限より短い", changes: &settings.Changes{TimeshiftWhileWatchingRetentionSeconds: new(599)}, wantErr: true},
		{name: "タイムシフトの保持時間の上限", changes: &settings.Changes{TimeshiftWhileWatchingRetentionSeconds: new(86400)}},
		{name: "タイムシフトの保持時間が上限より長い", changes: &settings.Changes{TimeshiftWhileWatchingRetentionSeconds: new(86401)}, wantErr: true},
		{name: "局ロゴの見分け方", changes: &settings.Changes{CMDetector: new(settings.CMDetectorLogo)}},
		{name: "知らない見分け方", changes: &settings.Changes{CMDetector: new("join_logo_scp")}, wantErr: true},
		{name: "ドロップの上限の上限", changes: &settings.Changes{HistoryMaxDrops: new(1000)}},
		{name: "ドロップの上限が負", changes: &settings.Changes{HistoryMaxDrops: new(-1)}, wantErr: true},
		{name: "ドロップの上限が大きすぎる", changes: &settings.Changes{HistoryMaxDrops: new(1001)}, wantErr: true},
		// 監査ログは、ほかの保持期間と違い、無期限 (0) にできない (#1869)。
		{name: "監査ログは 1 日から", changes: &settings.Changes{AuditRetentionDays: new(1)}},
		{name: "監査ログは無期限 (0 日) にできない", changes: &settings.Changes{AuditRetentionDays: new(0)}, wantErr: true},
		{name: "監査ログが 3650 日を超える", changes: &settings.Changes{AuditRetentionDays: new(3651)}, wantErr: true},
		{name: "監査ログの送信元の情報は無期限 (0 日) にできない", changes: &settings.Changes{AuditClientInfoRetentionDays: new(0)}, wantErr: true},
		{name: "連絡先を空にする", changes: &settings.Changes{WebPushSubject: new("")}},
		{name: "連絡先が mailto:", changes: &settings.Changes{WebPushSubject: new("mailto:admin@kotatsu.example")}},
		{name: "連絡先が https://", changes: &settings.Changes{WebPushSubject: new("https://kotatsu.example/contact")}},
		{name: "連絡先にスキームがない", changes: &settings.Changes{WebPushSubject: new("admin@kotatsu.example")}, wantErr: true},
		{name: "連絡先が http://", changes: &settings.Changes{WebPushSubject: new("http://kotatsu.example")}, wantErr: true},
		{name: "連絡先に空白がある", changes: &settings.Changes{WebPushSubject: new("mailto:admin @kotatsu.example")}, wantErr: true},
		{name: "連絡先に改行しない空白がある", changes: &settings.Changes{WebPushSubject: new("mailto:admin\u00a0@kotatsu.example")}, wantErr: true},
		{name: "連絡先がスキームだけ", changes: &settings.Changes{WebPushSubject: new("mailto:")}, wantErr: true},
		{name: "字幕のスレッドの数の上限", changes: &settings.Changes{CaptionThreads: new(256)}},
		{name: "字幕のスレッドの数が負", changes: &settings.Changes{CaptionThreads: new(-1)}, wantErr: true},
		{name: "字幕のスレッドの数が多すぎる", changes: &settings.Changes{CaptionThreads: new(257)}, wantErr: true},
		{name: "キャプチャの空き容量を残さない", changes: &settings.Changes{CaptureMinFreeBytes: new(int64(0))}},
		{name: "キャプチャの空き容量が負", changes: &settings.Changes{CaptureMinFreeBytes: new(int64(-1))}, wantErr: true},
		{name: "重複を避ける期間は 1 日から", changes: &settings.Changes{Rule: &settings.RuleChanges{DuplicateWindowDays: new(1)}}},
		{name: "重複を避ける期間が 0 日", changes: &settings.Changes{Rule: &settings.RuleChanges{DuplicateWindowDays: new(0)}}, wantErr: true},
		{name: "重複を避ける期間は 3650 日まで", changes: &settings.Changes{Rule: &settings.RuleChanges{DuplicateWindowDays: new(3650)}}},
		{name: "重複を避ける期間が 3650 日を超える", changes: &settings.Changes{Rule: &settings.RuleChanges{DuplicateWindowDays: new(3651)}}, wantErr: true},
		{
			name:    "重複を避ける期間を入れながら、区切らないようにはできない",
			changes: &settings.Changes{Rule: &settings.RuleChanges{DuplicateWindowDays: new(30), ClearDuplicateWindowDays: true}}, wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := settings.ValidateChanges(tt.changes)
			if tt.wantErr {
				require.ErrorIs(t, err, settings.ErrInvalidSettings)

				return
			}
			require.NoError(t, err)
		})
	}
}

// TestMerge は、録画設定のどの項目も、変えるとその項目だけが変わり、省くと元の値が残ることを確認する。
// 項目を足したときに重ね忘れると落ちるよう、項目は型から列挙する。
func TestMerge(t *testing.T) {
	t.Parallel()

	fields := reflect.TypeFor[domain.RecordingOverrides]()
	for i := range fields.NumField() {
		field := fields.Field(i)
		if field.Name == "CMDetector" {
			// 全体の見分け方は Changes.CMDetector で変えるので、録画設定に入れたものは検証で拒む (#1505)。
			continue
		}
		t.Run(field.Name, func(t *testing.T) {
			t.Parallel()

			base := &domain.RecordingOverrides{
				PoolID: new("main"), FileNameTemplate: new("{{.Name}}"), StartMarginSeconds: new(10), EndMarginSeconds: new(20), Priority: new(3),
				JoinSegments: new(true), DetectCM: new(true), GenerateCaptions: new(true), TranscodePreset: new("720p"), TranscodeFrameRate: new("30"),
			}
			want := *base
			changes := new(domain.RecordingOverrides)
			// 空の文字列、0、false も「変えない」ではなく、その値にすることとして扱う。
			zero := reflect.New(field.Type.Elem())
			reflect.ValueOf(changes).Elem().Field(i).Set(zero)
			reflect.ValueOf(&want).Elem().Field(i).Set(zero)

			assert.Equal(t, &want, settings.Merge(base, changes))
			assert.Equal(t, base, settings.Merge(base, nil))
		})
	}
}

// TestApplyRuleChanges は、ルールの既定値の変えた項目だけが重なり、変えていない項目は既定値のままであることを確認する。
func TestApplyRuleChanges(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		changes []*settings.RuleChanges
		want    *settings.RuleDefaults
	}{
		{
			name: "変えていなければ、イベントリレーへの追従と同じエピソードをまとめることだけが有効",
			want: &settings.RuleDefaults{AvoidDuplicates: false, DuplicateWindowDays: nil, FollowEventRelay: true, BundleSameEpisodes: true},
		},
		{
			name: "変えた項目だけを重ねる",
			changes: []*settings.RuleChanges{
				{AvoidDuplicates: new(true), DuplicateWindowDays: new(30)}, {FollowEventRelay: new(false)}, {BundleSameEpisodes: new(false)}, nil,
			},
			want: &settings.RuleDefaults{AvoidDuplicates: true, DuplicateWindowDays: new(30), FollowEventRelay: false, BundleSameEpisodes: false},
		},
		{
			name: "期間を区切らないように戻せる",
			changes: []*settings.RuleChanges{
				{AvoidDuplicates: new(true), DuplicateWindowDays: new(30)}, {ClearDuplicateWindowDays: true},
			},
			want: &settings.RuleDefaults{AvoidDuplicates: true, DuplicateWindowDays: nil, FollowEventRelay: true, BundleSameEpisodes: true},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, settings.ApplyRuleChanges(tt.changes...))
		})
	}
}

const (
	// md5A と md5B は、外字の MD5。
	md5A = "0123456789abcdef0123456789abcdef"
	md5B = "fedcba9876543210fedcba9876543210"

	// terrestrialKey は、地上波のサービスの 10 進のキー。bsKey と bsOtherKey は、BS のサービスのキー。
	terrestrialKey = "32736:1024"
	bsKey          = "4:101"
	bsOtherKey     = "4:103"
	// terrestrialChannel と bsChannel は、そのサービスの実況のチャンネル。
	terrestrialChannel = "jk1"
	bsChannel          = "jk101"
)

// TestEncodeDRCSReplacements は、外字の置き換えを、書いた外字だけ変え、正しくない置き換えを拒むことを確認する (#825)。
func TestEncodeDRCSReplacements(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		current map[string]string
		changes map[string]*string
		want    map[string]string
		wantErr bool
	}{
		{name: "足して、書いていない外字は変えない", current: map[string]string{md5A: "♪"}, changes: map[string]*string{md5B: new("♫")}, want: map[string]string{md5A: "♪", md5B: "♫"}},
		{name: "nil で消す", current: map[string]string{md5A: "♪", md5B: "♫"}, changes: map[string]*string{md5A: nil}, want: map[string]string{md5B: "♫"}},
		{name: "何もなければ空のマップ", want: map[string]string{}},
		{
			name: "大文字の MD5 は小文字にそろえる", current: map[string]string{md5A: "♪"},
			changes: map[string]*string{"0123456789ABCDEF0123456789ABCDEF": new("♬")}, want: map[string]string{md5A: "♬"},
		},
		{name: "文字数で数えて 4 文字まで", changes: map[string]*string{md5A: new("あいうえ")}, want: map[string]string{md5A: "あいうえ"}},
		{name: "5 文字は長すぎる", changes: map[string]*string{md5A: new("あいうえお")}, wantErr: true},
		{name: "空の文字には置き換えられない", changes: map[string]*string{md5A: new("")}, wantErr: true},
		{name: "MD5 の長さが違う", changes: map[string]*string{md5A[1:]: new("♪")}, wantErr: true},
		{name: "MD5 に 16 進でない字がある", changes: map[string]*string{"g" + md5A[1:]: new("♪")}, wantErr: true},
		{name: "消すときも MD5 を確認する", changes: map[string]*string{"unknown": nil}, wantErr: true},
		{name: "2000 個まで", current: replacements(1999), changes: map[string]*string{md5A: new("♪")}, want: withEntry(replacements(1999), md5A, "♪")},
		{name: "2001 個は多すぎる", current: replacements(2000), changes: map[string]*string{md5A: new("♪")}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			encoded, err := settings.EncodeDRCSReplacements(tt.current, tt.changes)
			assertEncoded(t, tt.want, tt.wantErr, encoded, err)
		})
	}
}

// TestEncodeJikkyoChannels は、実況のチャンネルの対応を、書いたサービスだけ変え、正しくない対応を拒むことを確認する (#1869)。
func TestEncodeJikkyoChannels(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		current map[string]string
		changes map[string]*string
		want    map[string]string
		wantErr bool
	}{
		{name: "足して、書いていないサービスは変えない", current: map[string]string{bsKey: bsChannel}, changes: map[string]*string{terrestrialKey: new(terrestrialChannel)}, want: map[string]string{bsKey: bsChannel, terrestrialKey: terrestrialChannel}},
		{name: "nil で消す", current: map[string]string{bsKey: bsChannel, bsOtherKey: "jk103"}, changes: map[string]*string{bsKey: nil}, want: map[string]string{bsOtherKey: "jk103"}},
		{name: "16 進のキーは 10 進にそろえる", changes: map[string]*string{"0x7FE0:0x400": new(terrestrialChannel)}, want: map[string]string{terrestrialKey: terrestrialChannel}},
		{name: "16 進のキーでも消せる", current: map[string]string{terrestrialKey: terrestrialChannel}, changes: map[string]*string{"0x7FE0:0x400": nil}, want: map[string]string{}},
		{name: "ID の上限", changes: map[string]*string{"65535:65535": new(terrestrialChannel)}, want: map[string]string{"65535:65535": terrestrialChannel}},
		{name: "ネットワーク ID が範囲の外", changes: map[string]*string{"65536:101": new(bsChannel)}, wantErr: true},
		{name: "サービス ID が範囲の外", changes: map[string]*string{"4:65536": new(bsChannel)}, wantErr: true},
		{name: "キーの区切りがない", changes: map[string]*string{"4-101": new(bsChannel)}, wantErr: true},
		{name: "チャンネルが jk で始まらない", changes: map[string]*string{bsKey: new("101")}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			encoded, err := settings.EncodeJikkyoChannels(tt.current, tt.changes)
			assertEncoded(t, tt.want, tt.wantErr, encoded, err)
		})
	}
}

// TestEncodePostProcessingWindows は、後処理の時間帯を、書いた種類だけ変え、正しくない時間帯を拒むことを確認する (#2613)。
func TestEncodePostProcessingWindows(t *testing.T) {
	t.Parallel()

	const kind, other = jobwindow.KindTranscode, jobwindow.KindCMDetect
	night, morning := jobwindow.Window{Start: 1380, End: 300}, jobwindow.Window{Start: 300, End: 600}
	type windows = map[jobwindow.Kind]jobwindow.Window

	tests := []struct {
		name    string
		current windows
		changes map[jobwindow.Kind]*jobwindow.Window
		want    windows
		wantErr bool
	}{
		{name: "足して、書いていない種類は変えない", current: windows{kind: night}, changes: map[jobwindow.Kind]*jobwindow.Window{other: &morning}, want: windows{kind: night, other: morning}},
		{name: "今の時間帯を書き換える", current: windows{kind: night}, changes: map[jobwindow.Kind]*jobwindow.Window{kind: &morning}, want: windows{kind: morning}},
		{name: "nil で外す", current: windows{kind: night, other: morning}, changes: map[jobwindow.Kind]*jobwindow.Window{kind: nil}, want: windows{other: morning}},
		{name: "知らない種類", changes: map[jobwindow.Kind]*jobwindow.Window{"unknown": &night}, wantErr: true},
		{name: "始まりと終わりが同じ", changes: map[jobwindow.Kind]*jobwindow.Window{kind: {Start: 60, End: 60}}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			encoded, err := settings.EncodePostProcessingWindows(tt.current, tt.changes)
			assertEncoded(t, tt.want, tt.wantErr, encoded, err)
		})
	}
}

// assertEncoded は、保存する JSON が want と同じか、wantErr なら設定の誤りで拒んだことを確認する。
func assertEncoded(t *testing.T, want any, wantErr bool, encoded []byte, err error) {
	t.Helper()

	if wantErr {
		require.ErrorIs(t, err, settings.ErrInvalidSettings)

		return
	}
	require.NoError(t, err)
	expected, err := json.Marshal(want)
	require.NoError(t, err)
	assert.JSONEq(t, string(expected), string(encoded))
}

// replacements は、n 個の外字の置き換えを返す。
func replacements(n int) map[string]string {
	result := make(map[string]string, n)
	for i := range n {
		result[fmt.Sprintf("%032x", i)] = "♪"
	}

	return result
}

// withEntry は、entries に 1 つ足して返す。
func withEntry(entries map[string]string, key, value string) map[string]string {
	entries[key] = value

	return entries
}

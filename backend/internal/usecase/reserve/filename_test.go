package reserve_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/usecase/reserve"
)

func TestWeekdayJa(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		at   time.Time
		want string
	}{
		{name: "日曜日", at: time.Date(2026, 10, 11, 0, 0, 0, 0, time.UTC), want: "日"},
		{name: "月曜日", at: time.Date(2026, 10, 12, 0, 0, 0, 0, time.UTC), want: "月"},
		{name: "土曜日", at: time.Date(2026, 10, 17, 23, 59, 0, 0, time.UTC), want: "土"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, reserve.WeekdayJa(tt.at))
		})
	}
}

// TestFileNameTemplatePresets は、よく使うテンプレートが、どれも解釈でき、EPGStation と同じものは EPGStation と同じ名前になることを確認する。
func TestFileNameTemplatePresets(t *testing.T) {
	t.Parallel()

	jst := time.FixedZone("JST", 9*60*60)
	start := time.Date(2026, 10, 12, 0, 30, 0, 0, jst)
	data := &reserve.FileNameData{
		StartAt: start, EndAt: start.Add(30 * time.Minute), ServiceName: "ＴＯＫＹＯ　ＭＸ１", ChannelType: "GR", Channel: "16",
		Name: "番組名ＭＡＸ　＃２", EventID: 1,
	}
	want := map[string]string{
		"既定値":            "2026-10-12 0030 ＴＯＫＹＯ　ＭＸ１ 番組名ＭＡＸ　＃２.m2ts",
		"EPGStation と同じ": "[26-10-12(月)_00-30][GR_TOKYO MX1]番組名MAX #2.m2ts",
	}
	presets := reserve.FileNameTemplatePresets()
	require.Len(t, presets, len(want))
	for _, preset := range presets {
		t.Run(preset.Name, func(t *testing.T) {
			t.Parallel()

			tmpl, err := reserve.ParseFileNameTemplate(preset.Template)
			require.NoError(t, err)
			got, err := kago.RenderName(tmpl, data, ".m2ts")
			require.NoError(t, err)
			assert.Equal(t, want[preset.Name], got)
		})
	}
}

// TestFileNameTemplateItems は、書き方のテーブルのどれもが、テンプレートとして解釈できることを確認する。
func TestFileNameTemplateItems(t *testing.T) {
	t.Parallel()

	for _, item := range reserve.FileNameTemplateItems() {
		t.Run(item.Snippet, func(t *testing.T) {
			t.Parallel()

			_, err := reserve.ParseFileNameTemplate(item.Snippet)
			assert.NoError(t, err)
		})
	}
}

// TestParseFileNameTemplateRejects は、当てはめる時間や結果の長さを際限なく延ばせる書き方を受け付けないことを確認する。
func TestParseFileNameTemplateRejects(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		text string
	}{
		{name: "繰り返し", text: `{{range 1000000}}x{{end}}`},
		{name: "条件の中の繰り返し", text: `{{if .Name}}{{range 10}}x{{end}}{{end}}`},
		{name: "テンプレートの定義と呼び出し", text: `{{define "a"}}x{{end}}{{template "a"}}`},
		{name: "長すぎる", text: strings.Repeat("x", 1025)},
		{name: "組み込みの関数", text: `{{printf "%01000000000d" 1}}`},
		{name: "変数", text: `{{$x := .Name}}{{$x}}`},
		{name: "知らない関数の呼び出し", text: `{{len .Name}}`},
		// 見本の番組では長さがほとんど増えないが、11 月 22 日のような日付では入れ子を 1 つ深くするごとに 2 倍になる (#2364)。
		{name: "Format の入れ子", text: "{{" + nestedFormat(22) + "}}"},
		{name: "メソッドへのパイプライン", text: `{{.StartAt.Format "2" | .StartAt.Format}}`},
		{name: "文字列からメソッドへのパイプライン", text: `{{"2" | .StartAt.Format}}`},
		{name: "メソッドの引数に項目", text: `{{.StartAt.Format .Name}}`},
		{name: "メソッドの引数に関数の結果", text: `{{.StartAt.Format (half "2")}}`},
		{name: "括弧で包んだ値のメソッドの入れ子", text: `{{(.StartAt).Format (.StartAt.Format "2")}}`},
		{name: "条件の中の Format の入れ子", text: `{{if .Name}}{{.StartAt.Format (.StartAt.Format "2")}}{{end}}`},
		{name: "メソッドの引数に数", text: `{{(.StartAt.AddDate 0 0 1).Format "02"}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := reserve.ParseFileNameTemplate(tt.text)
			require.ErrorIs(t, err, reserve.ErrInvalidSettings)
		})
	}
	for _, text := range []string{
		`{{if .Name}}{{half .Name}}{{else}}untitled{{end}}`,
		`{{with .ServiceName}}{{half .}}{{end}}`,
		`{{.StartAt.Format "2006-01-02"}} {{weekdayJa .StartAt}}`,
		`{{.StartAt.Format "2006" | half}}`,
		`{{half (.StartAt.Format "2006")}}`,
		`{{if .StartAt.Format "2006"}}x{{end}}`,
		`{{.StartAt.UTC.Format "15"}}`,
		`{{(.StartAt).Format "15"}}`,
		`{{with .StartAt}}{{.Format "15"}}{{end}}`,
		"{{.StartAt.Format `Jan Mon`}}",
		`{{.ChannelType}}/{{.StartAt.Format "2006-01"}}/{{.Name}}`,
	} {
		_, err := reserve.ParseFileNameTemplate(text)
		assert.NoError(t, err, text)
	}
}

// nestedFormat は、.StartAt.Format の引数に .StartAt.Format の結果を渡す入れ子を depth 回重ねた式を返す。
func nestedFormat(depth int) string {
	expr := `.StartAt.Format "2"`
	for range depth {
		expr = ".StartAt.Format (" + expr + ")"
	}

	return expr
}

// TestRenderFileName は、テンプレートに書いた / だけをディレクトリの区切りにし、値に入っている / は、
// half で半角になる全角のものも含めて取り除くことを確認する。
func TestRenderFileName(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 10, 12, 0, 30, 0, 0, time.UTC)
	data := &reserve.FileNameData{
		StartAt: start, EndAt: start.Add(time.Hour), ServiceName: "ＴＶ／１", ChannelType: "GR", Channel: "16", Name: "前編/後編＼完結", EventID: 1,
	}
	tmpl, err := reserve.ParseFileNameTemplate(`{{.ChannelType}}/{{half .ServiceName}}/{{half .Name}}`)
	require.NoError(t, err)
	got, err := reserve.RenderFileName(tmpl, data, ".m2ts")
	require.NoError(t, err)
	assert.Equal(t, "GR/TV1/前編後編完結.m2ts", got)
}

// TestRenderFileNameRemovesWindowsUnsafeCharacters は、half で半角になった : や * も、
// Windows で使えないので、ファイル名から取り除くことを確認する (#881)。
func TestRenderFileNameRemovesWindowsUnsafeCharacters(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 10, 12, 0, 30, 0, 0, time.UTC)
	data := &reserve.FileNameData{
		StartAt: start, EndAt: start.Add(time.Hour), ServiceName: "ＴＶ１", ChannelType: "GR", Channel: "16", Name: "第１話：前編＊", EventID: 1,
	}
	tmpl, err := reserve.ParseFileNameTemplate(`{{half .Name}}`)
	require.NoError(t, err)
	got, err := reserve.RenderFileName(tmpl, data, ".m2ts")
	require.NoError(t, err)
	assert.Equal(t, "第1話前編.m2ts", got)
}

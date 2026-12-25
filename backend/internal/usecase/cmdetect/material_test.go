package cmdetect_test

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/usecase/cmdetect"
	"github.com/SlashNephy/kotatsu/internal/usecase/cmdetect/logo"
)

// TestMaterialsRoundTrip は、材料を書いて読み戻すと、時刻はマイクロ秒、点数は 1e-4、明るさと肌理は 0.01 の粒度で一致することを確認する (#1507)。
func TestMaterialsRoundTrip(t *testing.T) {
	t.Parallel()

	want := []cmdetect.SegmentMaterial{
		{Path: "main/a.m2ts#100", Material: &cmdetect.Material{
			Fps: 30000.0 / 1001, Duration: 42*time.Second + 500*time.Millisecond, Corner: logo.TopLeft, Box: logo.Box{X: 10, Y: 20, W: 30, H: 40},
			Times: []float64{0.567233, 0.600600, 0.633966, 2.1},
			Measures: []logo.Measure{
				{Score: 0.41234, Brightness: 200.5, Texture: 3.25},
				{Score: -0.2, Brightness: 0, Texture: 0},
				{Score: 1, Brightness: 255, Texture: 80.125},
				{Score: 0, Brightness: 12.345, Texture: 0.01},
			},
		}},
		{Path: "main/b.m2ts#200", Material: &cmdetect.Material{
			Fps: 59.94, Duration: 0, Corner: logo.BottomRight, Box: logo.Box{X: 1, Y: 2, W: 3, H: 4},
			Times: []float64{0}, Measures: []logo.Measure{{Score: 0.3, Brightness: 100, Texture: 5}},
		}},
	}
	// 1 つ目のセグメントには、今の見分け方の境目の候補がある (#1506)。2 つ目は、材料を読めなかった回とする。
	cmdetect.SetMaterialBounds(want[0].Material, []float64{12.1, 72.7, 216.9}, 1817.3, -0.418)
	data, err := cmdetect.EncodeMaterials(want)
	require.NoError(t, err)
	got, err := cmdetect.DecodeMaterials(data)
	require.NoError(t, err)
	ats, duration, offset := cmdetect.MaterialBounds(got[0].Material)
	assert.Equal(t, []float64{12.1, 72.7, 216.9}, ats)
	assert.InDelta(t, 1817.3, duration, 1e-9)
	assert.InDelta(t, -0.418, offset, 1e-9)
	ats, _, _ = cmdetect.MaterialBounds(got[1].Material)
	assert.Nil(t, ats)

	require.Len(t, got, len(want))
	for i := range want {
		w, g := want[i].Material, got[i].Material
		assert.Equal(t, want[i].Path, got[i].Path)
		assert.InDelta(t, w.Fps, g.Fps, 1e-9)
		assert.Equal(t, w.Duration, g.Duration)
		assert.Equal(t, w.Corner, g.Corner)
		assert.Equal(t, w.Box, g.Box)
		require.Len(t, g.Times, len(w.Times))
		require.Len(t, g.Measures, len(w.Measures))
		for j := range w.Times {
			assert.InDelta(t, w.Times[j], g.Times[j], 1e-6)
			assert.InDelta(t, w.Measures[j].Score, g.Measures[j].Score, 0.5e-4)
			assert.InDelta(t, w.Measures[j].Brightness, g.Measures[j].Brightness, 0.005)
			assert.InDelta(t, w.Measures[j].Texture, g.Measures[j].Texture, 0.005)
		}
	}
}

// TestDecodeMaterialsRejects は、壊れた材料と、途中で切れた材料を、読み戻さずに読み直しに回すことを確認する (#1507)。
func TestDecodeMaterialsRejects(t *testing.T) {
	t.Parallel()

	data, err := cmdetect.EncodeMaterials([]cmdetect.SegmentMaterial{{Path: "main/a.m2ts#1", Material: &cmdetect.Material{
		Fps: 30, Duration: time.Second, Corner: logo.TopRight, Box: logo.Box{X: 0, Y: 0, W: 1, H: 1},
		Times: []float64{0, 1.0 / 30}, Measures: []logo.Measure{{Score: 0, Brightness: 0, Texture: 0}, {Score: 0, Brightness: 0, Texture: 0}},
	}}})
	require.NoError(t, err)

	tests := []struct {
		name string
		data []byte
	}{
		{name: "not gzip", data: []byte("not a material")},
		{name: "truncated", data: data[:len(data)/2]},
		{name: "empty", data: []byte{}},
		{name: "a frame count that overflows", data: rawMaterial(t, `{"version":1,"segments":[{"path":"a","fps":30,"frames":922337203685477581}]}`)},
		{name: "another format version", data: rawMaterial(t, `{"version":0,"segments":[]}`)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := cmdetect.DecodeMaterials(tt.data)
			assert.Error(t, err)
		})
	}
}

// TestMaterialsKeepLongGaps は、int32 のマイクロ秒 (約 2147 秒) に収まらない時刻の空きも、書いて読み戻すと元のままになることを確認する。
func TestMaterialsKeepLongGaps(t *testing.T) {
	t.Parallel()

	const longest = 2147.483647
	tests := []struct {
		name  string
		times []float64
	}{
		{name: "int32 に収まる最も長い空き", times: []float64{0, 1, 1 + longest, 2 + longest}},
		{name: "int32 を 1 マイクロ秒超える空き", times: []float64{0, 1, 1 + longest + 1e-6, 2 + longest}},
		{name: "半日の空きが 2 回", times: []float64{0.5, 43200.5, 43201.5, 86401.5}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			end := tt.times[len(tt.times)-1] + 1
			data, err := cmdetect.EncodeMaterials([]cmdetect.SegmentMaterial{{Path: "main/a.m2ts#1", Material: &cmdetect.Material{
				Fps: 1, Duration: time.Duration(end * float64(time.Second)), Corner: logo.TopRight, Box: logo.Box{X: 0, Y: 0, W: 1, H: 1},
				Times: tt.times, Measures: make([]logo.Measure, len(tt.times)),
			}}})
			require.NoError(t, err)
			got, err := cmdetect.DecodeMaterials(data)
			require.NoError(t, err)
			assert.InDeltaSlice(t, tt.times, got[0].Material.Times, 1e-6)
		})
	}
}

// TestDecodeMaterialsClosedGap は、空きを詰めていたころの材料のうち、フレームの時刻の終わりがファイルの長さより 10 秒以上短いものだけを、
// 読み直しに回すことを確認する。
func TestDecodeMaterialsClosedGap(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// segment は、材料の JSON のうち、セグメントの長さの項目。フレームは 1 枚で、時刻は、書かなければ 0 秒から 1 秒まで。
		segment string
		want    bool
	}{
		{name: "空きのない録画", segment: `"durationUs":1000000`, want: true},
		{name: "終わりの 10 秒より短い欠け", segment: `"durationUs":10900000`, want: true},
		{name: "ファイルの長さが 10 秒長い", segment: `"durationUs":11000000`, want: false},
		{name: "無音を読んだときの長さが 10 秒長い", segment: `"durationUs":0,"boundsDuration":11`, want: false},
		// フレームの時刻は 2 秒から 3 秒まで。無音の時刻は、フレームの時刻より 2 秒小さい。
		{name: "無音の時刻との差を除くと 10 秒長い", segment: `"durationUs":0,"firstUs":2000000,"offset":-2,"boundsDuration":11`, want: false},
		{name: "無音の時刻との差を除くと 10 秒より短い", segment: `"durationUs":0,"firstUs":2000000,"offset":2,"boundsDuration":14.5`, want: true},
		{name: "ファイルの長さが分からない", segment: `"durationUs":0`, want: true},
		{name: "空きを残すようにした後の材料", segment: `"durationUs":11000000,"longGaps":[]`, want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// 1 フレームの材料の数の並びは、点数、明るさ、肌理の 6 バイト。
			data := rawMaterial(t, `{"version":5,"segments":[{"path":"a","fps":1,"frames":1,`+tt.segment+`}]}`, make([]byte, 6)...)
			got, err := cmdetect.DecodeMaterials(data)
			if !tt.want {
				require.ErrorContains(t, err, "closed gaps")

				return
			}
			require.NoError(t, err)
			assert.Len(t, got, 1)
		})
	}
}

// rawMaterial は、header の JSON と数の並び body を持つ材料を、EncodeMaterials と同じ包み方で作る。
func rawMaterial(t *testing.T, header string, body ...byte) []byte {
	t.Helper()

	var out bytes.Buffer
	zw := gzip.NewWriter(&out)
	size, err := binary.Append(nil, binary.LittleEndian, int32(float64(len(header))))
	require.NoError(t, err)
	_, err = zw.Write(slices.Concat(size, []byte(header), body))
	require.NoError(t, err)
	require.NoError(t, zw.Close())

	return out.Bytes()
}

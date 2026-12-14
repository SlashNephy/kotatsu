package model_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/web/graph/model"
)

// TestRecordingStreamStructure は、記録したストリームの構成の JSON を、GraphQL の型にすることを確認する (#2790)。
func TestRecordingStreamStructure(t *testing.T) {
	t.Parallel()

	t.Run("記録がなければ null", func(t *testing.T) {
		t.Parallel()

		for _, encoded := range [][]byte{nil, {}} {
			got, err := model.Recording{StreamStructureJSON: encoded}.StreamStructure()
			require.NoError(t, err)
			assert.Nil(t, got)
		}
	})

	t.Run("構成", func(t *testing.T) {
		t.Parallel()

		got, err := model.Recording{StreamStructureJSON: []byte(`{
			"programs": [{"number": 1024, "pmtPid": 496, "pcrPid": 511, "cas": [], "streams": [{"pid": 256, "streamType": 2}]}],
			"network": {"networkId": 32736, "name": "", "transportStreams": [
				{"transportStreamId": 32736, "originalNetworkId": 32736,
				 "terrestrial": {"areaCode": 1445, "guardInterval": 2, "transmissionMode": 2, "frequencies": [3311]}, "services": []},
				{"transportStreamId": 16400, "originalNetworkId": 4, "satelliteFrequencyKHz": 11727480, "services": []}]},
			"services": [{"serviceId": 1024, "providerName": "", "name": "", "freeCaMode": false}]
		}`)}.StreamStructure()
		require.NoError(t, err)
		require.NotNil(t, got)
		assert.Nil(t, got.TransportStreamID)
		assert.Nil(t, got.Broadcaster)
		require.Len(t, got.Programs, 1)
		assert.Equal(t, []*model.StreamStructureStream{{Pid: 256, StreamType: 2, ComponentTag: nil}}, got.Programs[0].Streams)
		assert.Empty(t, got.Programs[0].Cas)
		require.NotNil(t, got.Network)
		require.Len(t, got.Network.TransportStreams, 2)
		// 地上分配システム記述子の周波数は 1/7 MHz 単位なので、3311 は 473 MHz。
		assert.Equal(t, []float64{473}, got.Network.TransportStreams[0].Terrestrial.FrequenciesMHz)
		assert.Equal(t, new(11727480), got.Network.TransportStreams[1].SatelliteFrequencyKHz)
		assert.Nil(t, got.Network.TransportStreams[1].Terrestrial)
		require.Len(t, got.Services, 1)
		assert.Nil(t, got.Services[0].ServiceType)
	})

	t.Run("壊れた JSON はエラー", func(t *testing.T) {
		t.Parallel()

		_, err := model.Recording{StreamStructureJSON: []byte(`{`)}.StreamStructure()
		require.Error(t, err)
	})
}

package graph_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestNextRecordedEpisode は、録画の次のエピソードの録画を返し、なければ null を返すことを確認する (#3273)。
func TestNextRecordedEpisode(t *testing.T) {
	t.Parallel()

	f, dir := newRecordingFixture(t)
	third := f.addRecording(t, dir, "霧笛の港 #3", "completed", 3*time.Hour)
	fourth := f.addRecording(t, dir, "霧笛の港 #4", "partial", 2*time.Hour)

	type recording struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	read := func(recordingID string) *recording {
		t.Helper()

		var node struct {
			Node struct {
				NextRecordedEpisode *recording `json:"nextRecordedEpisode"`
			} `json:"node"`
		}
		require.Empty(t, f.query(t, `query($id: ID!) { node(id: $id) { ... on Recording { nextRecordedEpisode { id name } } } }`,
			map[string]any{varID: recordingID}, &node))

		return node.Node.NextRecordedEpisode
	}

	assert.Equal(t, &recording{ID: fourth, Name: "霧笛の港 #4"}, read(third))
	assert.Nil(t, read(fourth))
}

package graph

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestDropLateWrites は、ハンドラーが返った後の書き込みが、応答に届かないことを確認する。
// 届くと、使い回したバッファを通して、次の応答に混ざることがある。
func TestDropLateWrites(t *testing.T) {
	t.Parallel()

	var kept http.ResponseWriter
	recorder := httptest.NewRecorder()
	dropLateWrites(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		kept = w
		_, err := w.Write([]byte("in time"))
		assert.NoError(t, err)
	})).ServeHTTP(recorder, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil))
	require.False(t, recorder.Flushed)

	_, err := kept.Write([]byte("late"))
	require.Error(t, err)
	flusher, ok := kept.(http.Flusher)
	require.True(t, ok)
	flusher.Flush()

	assert.Equal(t, "in time", recorder.Body.String())
	assert.False(t, recorder.Flushed)
}

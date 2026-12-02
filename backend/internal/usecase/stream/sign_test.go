package stream_test

import (
	"net/url"
	"strconv"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/usecase/stream"
)

// keyMaterial は、テストのアプリの秘密キー。
const keyMaterial = "kotatsu-stream-test-application-key-0123456789"

func newSigner(t *testing.T, key string) *stream.Signer {
	t.Helper()

	signer, err := stream.NewSigner(key)
	require.NoError(t, err)

	return signer
}

// signedQuery は、resource に署名した URL のパスが resource であることを確認し、そのクエリを返す。
func signedQuery(t *testing.T, signed *stream.SignedURL, resource string) url.Values {
	t.Helper()

	parsed, err := url.Parse(signed.URL)
	require.NoError(t, err)
	require.Equal(t, resource, parsed.Path)

	return parsed.Query()
}

// flipFirstHex は、16 進の文字列 sig の 1 文字目を別の文字に替える。
func flipFirstHex(sig string) string {
	if sig[0] == '0' {
		return "1" + sig[1:]
	}

	return "0" + sig[1:]
}

// TestSigner は、署名付き URL が、署名したリソース、ユーザー、URL の記録、有効期限の組でだけ通ることを確認する (設計書 9.6、#1757)。
func TestSigner(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC)
	userID := uuid.MustParse("0199d000-0000-7000-8000-0000000000a1")
	urlID := uuid.MustParse("0199d000-0000-7000-8000-0000000000b1")
	recordingA := uuid.MustParse("0199d000-0000-7000-8000-0000000000c1")
	recordingB := uuid.MustParse("0199d000-0000-7000-8000-0000000000c2")
	service := stream.ServicePath(3273601024)
	recording := stream.RecordingPath(recordingA)
	signer := newSigner(t, keyMaterial)
	serviceQuery := signedQuery(t, signer.Sign(service, userID, urlID, now.Add(stream.LiveURLLifetime)), service)
	recordingQuery := signedQuery(t, signer.Sign(recording, userID, urlID, now.Add(stream.LiveURLLifetime)), recording)
	with := func(query url.Values, key, value string) func() url.Values {
		return func() url.Values {
			q := query.Clone()
			q.Set(key, value)

			return q
		}
	}
	without := func(query url.Values, key string) func() url.Values {
		return func() url.Values {
			q := query.Clone()
			q.Del(key)

			return q
		}
	}

	tests := []struct {
		name     string
		signer   *stream.Signer
		resource string
		query    func() url.Values
		now      time.Time
		wantErr  bool
	}{
		{name: "サービスに署名したとおり", signer: signer, resource: service, query: serviceQuery.Clone, now: now, wantErr: false},
		{name: "録画に署名したとおり", signer: signer, resource: recording, query: recordingQuery.Clone, now: now, wantErr: false},
		{name: "署名しないクエリは変えてよい", signer: signer, resource: service, query: with(serviceQuery, "start", "120"), now: now, wantErr: false},
		{name: "別のサービス", signer: signer, resource: stream.ServicePath(3273601025), query: serviceQuery.Clone, now: now, wantErr: true},
		{name: "画面の経路", signer: signer, resource: "/internal/streams/services/3273601024", query: serviceQuery.Clone, now: now, wantErr: true},
		{name: "録画 A の署名を録画 B に使う", signer: signer, resource: stream.RecordingPath(recordingB), query: recordingQuery.Clone, now: now, wantErr: true},
		{name: "録画の署名をライブ視聴に使う", signer: signer, resource: service, query: recordingQuery.Clone, now: now, wantErr: true},
		{name: "別のユーザー", signer: signer, resource: service, query: with(serviceQuery, "user", "0199d000-0000-7000-8000-0000000000a2"), now: now, wantErr: true},
		{name: "別の URL の記録", signer: signer, resource: service, query: with(serviceQuery, "id", "0199d000-0000-7000-8000-0000000000b2"), now: now, wantErr: true},
		{
			name: "有効期限を延ばした", signer: signer, resource: service, now: now, wantErr: true,
			query: with(serviceQuery, "expires", strconv.FormatInt(now.Add(7*24*time.Hour).Unix(), 10)),
		},
		{name: "署名を変えた", signer: signer, resource: service, query: with(serviceQuery, "sig", flipFirstHex(serviceQuery.Get("sig"))), now: now, wantErr: true},
		{name: "署名がない", signer: signer, resource: service, query: without(serviceQuery, "sig"), now: now, wantErr: true},
		{name: "ユーザーがない", signer: signer, resource: service, query: without(serviceQuery, "user"), now: now, wantErr: true},
		{name: "ユーザーが UUID でない", signer: signer, resource: service, query: with(serviceQuery, "user", "admin"), now: now, wantErr: true},
		{name: "URL の記録がない", signer: signer, resource: service, query: without(serviceQuery, "id"), now: now, wantErr: true},
		{name: "URL の記録が UUID でない", signer: signer, resource: service, query: with(serviceQuery, "id", "1"), now: now, wantErr: true},
		{name: "有効期限がない", signer: signer, resource: service, query: without(serviceQuery, "expires"), now: now, wantErr: true},
		{name: "有効期限が数でない", signer: signer, resource: service, query: with(serviceQuery, "expires", "tomorrow"), now: now, wantErr: true},
		{name: "有効期限が int64 に収まらない", signer: signer, resource: service, query: with(serviceQuery, "expires", "9223372036854775808"), now: now, wantErr: true},
		{name: "期限が切れた", signer: signer, resource: service, query: serviceQuery.Clone, now: now.Add(time.Hour), wantErr: true},
		{name: "秘密キーが違う", signer: newSigner(t, keyMaterial+"!"), resource: service, query: serviceQuery.Clone, now: now, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := tt.signer.Verify(tt.resource, tt.query(), tt.now)
			if tt.wantErr {
				require.ErrorIs(t, err, stream.ErrInvalidSignature)
				assert.Nil(t, got)

				return
			}
			require.NoError(t, err)
			assert.Equal(t, &stream.Verified{UserID: userID, URLID: urlID}, got)
		})
	}
}

// TestSignerExpiry は、秒未満を含む期限で署名したら、URL には秒に切り捨てた期限を載せ、その時刻の直前まで通すことを確認する (#2350)。
func TestSignerExpiry(t *testing.T) {
	t.Parallel()

	userID := uuid.MustParse("0199d000-0000-7000-8000-0000000000a1")
	urlID := uuid.MustParse("0199d000-0000-7000-8000-0000000000b1")
	resource := stream.ServicePath(3273601024)
	signer := newSigner(t, keyMaterial)
	signed := signer.Sign(resource, userID, urlID, time.Date(2026, 10, 10, 13, 0, 0, 900_000_000, time.UTC))
	expiresAt := time.Date(2026, 10, 10, 13, 0, 0, 0, time.UTC)
	assert.Equal(t, expiresAt, signed.ExpiresAt)
	query := signedQuery(t, signed, resource)
	assert.Equal(t, strconv.FormatInt(expiresAt.Unix(), 10), query.Get("expires"))

	tests := []struct {
		name    string
		now     time.Time
		wantErr bool
	}{
		{name: "期限の直前", now: expiresAt.Add(-time.Nanosecond), wantErr: false},
		{name: "期限の時刻", now: expiresAt, wantErr: true},
		{name: "期限の後", now: expiresAt.Add(500 * time.Millisecond), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := signer.Verify(resource, query, tt.now)
			if tt.wantErr {
				require.ErrorIs(t, err, stream.ErrInvalidSignature)

				return
			}
			require.NoError(t, err)
		})
	}
}

func TestNewSignerRequiresSecret(t *testing.T) {
	t.Parallel()

	_, err := stream.NewSigner("")
	require.ErrorIs(t, err, stream.ErrNoKey)
}

// TestRecordingURLLifetime は、録画の署名付き URL の有効期限を、録画の長さに 1 時間を足した長さにし、
// 長さが負なら 0 とみなすことを確認する (#1756)。
func TestRecordingURLLifetime(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		length time.Duration
		want   time.Duration
	}{
		{name: "30 分の録画", length: 30 * time.Minute, want: 90 * time.Minute},
		{name: "長さが 0", length: 0, want: time.Hour},
		{name: "長さが負", length: -10 * time.Minute, want: time.Hour},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, stream.RecordingURLLifetime(tt.length))
		})
	}
}

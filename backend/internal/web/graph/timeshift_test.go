package graph_test

import (
	"bytes"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/jobs"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/lib/ts"
	"github.com/SlashNephy/kotatsu/internal/usecase/auth"
	"github.com/SlashNephy/kotatsu/internal/usecase/timeshift"
	"github.com/SlashNephy/kotatsu/internal/web/graph"
)

const (
	// timeshiftServiceKey は、faketuner の GR のサービス。
	timeshiftServiceKey = 3273601024
	varServiceID        = "serviceId"
	varRetention        = "retentionSeconds"
	timeshiftChannels   = `{ timeshiftChannels { service { id } retentionSeconds bufferedFrom bufferedUntil recording } }`
	setTimeshiftChannel = `mutation($serviceId: ID!, $retentionSeconds: Int) {
		setTimeshiftChannel(serviceId: $serviceId, retentionSeconds: $retentionSeconds) { service { id } retentionSeconds bufferedFrom bufferedUntil recording } }`
	removeTimeshiftChannel = `mutation($serviceId: ID!) { removeTimeshiftChannel(serviceId: $serviceId) }`
)

type timeshiftChannel struct {
	Service struct {
		ID string `json:"id"`
	} `json:"service"`
	RetentionSeconds int        `json:"retentionSeconds"`
	BufferedFrom     *time.Time `json:"bufferedFrom"`
	BufferedUntil    *time.Time `json:"bufferedUntil"`
	Recording        bool       `json:"recording"`
}

func timeshiftServiceID() string {
	return graph.GlobalID("Service", strconv.FormatInt(timeshiftServiceKey, 10))
}

// listTimeshiftChannels は、タイムシフトで録るチャンネルの一覧を読む。
func (f *fixture) listTimeshiftChannels(t *testing.T) []timeshiftChannel {
	t.Helper()

	var got struct {
		TimeshiftChannels []timeshiftChannel `json:"timeshiftChannels"`
	}
	require.Empty(t, f.query(t, timeshiftChannels, nil, &got))

	return got.TimeshiftChannels
}

// lastTimeshiftAuditAction は、タイムシフトのチャンネルの、最も新しい監査ログの操作の種類を返す。
func (f *fixture) lastTimeshiftAuditAction(t *testing.T) string {
	t.Helper()

	var action string
	require.NoError(t, f.pool.QueryRow(t.Context(),
		"SELECT action FROM audit_events WHERE target_type = 'timeshift_channel' AND target_id = '3273601024' ORDER BY occurred_at DESC, id DESC LIMIT 1").Scan(&action))

	return action
}

// TestTimeshiftChannels は、管理者だけが、タイムシフトで録るチャンネルを読み、足し、保持時間を変え、外せることと、
// バッファの範囲と録っているかを返すことを確認する。
func TestTimeshiftChannels(t *testing.T) {
	t.Parallel()

	f := newFixture(t, &graph.Options{TimeshiftDir: t.TempDir()})
	f.syncEPG(t)
	set := map[string]any{varServiceID: timeshiftServiceID()}

	// 管理者でなければ、読むことも変えることもできない。
	assert.Equal(t, []string{codeForbidden}, f.query(t, `{ timeshiftAvailable }`, nil, nil))
	assert.Equal(t, []string{codeForbidden}, f.query(t, timeshiftChannels, nil, nil))
	assert.Equal(t, []string{codeForbidden}, f.query(t, setTimeshiftChannel, set, nil))
	assert.Equal(t, []string{codeForbidden}, f.query(t, removeTimeshiftChannel, set, nil))

	admin := f.as(t, adminName, domain.RoleAdmin)
	var available struct {
		TimeshiftAvailable bool `json:"timeshiftAvailable"`
	}
	require.Empty(t, admin.query(t, `{ timeshiftAvailable }`, nil, &available))
	assert.True(t, available.TimeshiftAvailable)
	assert.Empty(t, admin.listTimeshiftChannels(t))

	// 保持時間を省くと、既定の 2 時間にする。まだ録っていないので、バッファは空。
	var added struct {
		SetTimeshiftChannel timeshiftChannel `json:"setTimeshiftChannel"`
	}
	require.Empty(t, admin.query(t, setTimeshiftChannel, set, &added))
	want := timeshiftChannel{RetentionSeconds: 7200, BufferedFrom: nil, BufferedUntil: nil, Recording: false}
	want.Service.ID = timeshiftServiceID()
	assert.Equal(t, want, added.SetTimeshiftChannel)
	assert.Equal(t, []timeshiftChannel{want}, admin.listTimeshiftChannels(t))
	assert.Equal(t, "timeshift_channel.updated", admin.lastTimeshiftAuditAction(t))

	// 書き終えたチャンクと、書いている途中のチャンクがある。書いている途中のものは、今まで録れている。
	now := f.clock.Now()
	exec := func(sql string, args ...any) {
		t.Helper()
		_, err := f.pool.Exec(t.Context(), sql, args...)
		require.NoError(t, err)
	}
	exec(`INSERT INTO timeshift_chunks (id, service_id, path, size, started_at, ended_at, created_at)
		VALUES ($1, $2, 'a.m2ts', 1, $3, $4, $3), ($5, $2, 'b.m2ts', 1, $4, NULL, $4)`,
		id.New(), timeshiftServiceKey, now.Add(-time.Hour), now.Add(-55*time.Minute), id.New())
	got := admin.listTimeshiftChannels(t)
	require.Len(t, got, 1)
	require.NotNil(t, got[0].BufferedFrom)
	require.NotNil(t, got[0].BufferedUntil)
	assert.True(t, got[0].BufferedFrom.Equal(now.Add(-time.Hour)), got[0].BufferedFrom)
	assert.True(t, got[0].BufferedUntil.Equal(now), got[0].BufferedUntil)

	// 担当の mikan がいて、リースが切れていなければ、録っている。リースが切れていれば、録っていない。
	holder := id.New()
	exec(`INSERT INTO timeshift_assignments (id, service_id, priority, state, generation, holder, lease_expires_at, created_at, updated_at)
		VALUES ($1, $2, 0, 'recording', 1, $3, $4, $5, $5)`, id.New(), timeshiftServiceKey, holder, now.Add(time.Minute), now)
	assert.True(t, admin.listTimeshiftChannels(t)[0].Recording)
	exec(`UPDATE timeshift_assignments SET lease_expires_at = $1`, now.Add(-time.Second))
	assert.False(t, admin.listTimeshiftChannels(t)[0].Recording)

	// 保持時間を変える。
	require.Empty(t, admin.query(t, setTimeshiftChannel, map[string]any{varServiceID: timeshiftServiceID(), varRetention: 3600}, &added))
	assert.Equal(t, 3600, added.SetTimeshiftChannel.RetentionSeconds)
	assert.Equal(t, 3600, admin.listTimeshiftChannels(t)[0].RetentionSeconds)

	// 外すと、一覧から消え、外したサービスの ID を返す。もう一度外そうとすると、NOT_FOUND を返す。
	var removed struct {
		RemoveTimeshiftChannel string `json:"removeTimeshiftChannel"`
	}
	require.Empty(t, admin.query(t, removeTimeshiftChannel, set, &removed))
	assert.Equal(t, timeshiftServiceID(), removed.RemoveTimeshiftChannel)
	assert.Empty(t, admin.listTimeshiftChannels(t))
	assert.Equal(t, "timeshift_channel.deleted", admin.lastTimeshiftAuditAction(t))
	assert.Equal(t, []string{codeNotFound}, admin.query(t, removeTimeshiftChannel, set, nil))

	// 第三者に影響しない設定の変更なので、直前の認証から時間が経っても、再認証を求めない (設計書 9.5)。
	f.clock.Advance(auth.RecentAuthenticationWindow + time.Second)
	assert.Empty(t, admin.query(t, setTimeshiftChannel, set, nil))
	assert.Empty(t, admin.query(t, removeTimeshiftChannel, set, nil))
}

// TestSetTimeshiftChannelRejectsInvalidInput は、範囲外の保持時間と、ないサービスを拒み、保存しないことを確認する。
func TestSetTimeshiftChannelRejectsInvalidInput(t *testing.T) {
	t.Parallel()

	f := newFixture(t, &graph.Options{TimeshiftDir: t.TempDir()})
	f.syncEPG(t)
	admin := f.as(t, adminName, domain.RoleAdmin)

	tests := []struct {
		name      string
		serviceID string
		retention int
		want      string
	}{
		{name: "下限より短い保持時間", serviceID: timeshiftServiceID(), retention: 599, want: codeBadUserInput},
		{name: "上限より長い保持時間", serviceID: timeshiftServiceID(), retention: 86401, want: codeBadUserInput},
		{name: "存在しないサービス", serviceID: graph.GlobalID("Service", "999999"), retention: 3600, want: codeNotFound},
		{name: "サービスでない ID", serviceID: graph.GlobalID("Rule", "1"), retention: 3600, want: codeBadUserInput},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			variables := map[string]any{varServiceID: tt.serviceID, varRetention: tt.retention}
			assert.Equal(t, []string{tt.want}, admin.query(t, setTimeshiftChannel, variables, nil))
		})
	}
	// 下限と上限そのものは受け付ける。拒んだものは保存していない。
	for _, retention := range []int{600, 86400} {
		require.Empty(t, admin.query(t, setTimeshiftChannel, map[string]any{varServiceID: timeshiftServiceID(), varRetention: retention}, nil), retention)
	}
	got := admin.listTimeshiftChannels(t)
	require.Len(t, got, 1)
	assert.Equal(t, 86400, got[0].RetentionSeconds)
}

// TestTimeshiftUnavailable は、タイムシフトのディレクトリを設定していない tenban では、使えないことを返し、
// チャンネルを足させないことを確認する。neko は、足されたチャンネルの担当の行を作るので、ここで止める。
func TestTimeshiftUnavailable(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	f.syncEPG(t)
	admin := f.as(t, adminName, domain.RoleAdmin)
	var available struct {
		TimeshiftAvailable bool `json:"timeshiftAvailable"`
	}
	require.Empty(t, admin.query(t, `{ timeshiftAvailable }`, nil, &available))
	assert.False(t, available.TimeshiftAvailable)
	set := map[string]any{varServiceID: timeshiftServiceID(), varRetention: 3600}
	assert.Equal(t, []string{codeConflict}, admin.query(t, setTimeshiftChannel, set, nil))
	assert.Empty(t, admin.listTimeshiftChannels(t))

	// 前に設定したチャンネルは、使えなくなっても外せる。
	_, err := f.pool.Exec(t.Context(), `INSERT INTO timeshift_channels (service_id, retention_seconds, created_at, updated_at, updated_by)
		VALUES ($1, 3600, $2, $2, NULL)`, timeshiftServiceKey, f.clock.Now())
	require.NoError(t, err)
	require.Empty(t, admin.query(t, removeTimeshiftChannel, map[string]any{varServiceID: timeshiftServiceID()}, nil))
	assert.Empty(t, admin.listTimeshiftChannels(t))
}

const timeshiftPrograms = `query($id: ID!) { node(id: $id) { ... on Service {
	timeshiftPrograms { service { id } eventId name startAt endAt playableFrom fromStart gaps { from to } streamUrl hlsUrl } } } }`

type timeshiftProgram struct {
	Service struct {
		ID string `json:"id"`
	} `json:"service"`
	EventID      int        `json:"eventId"`
	Name         string     `json:"name"`
	StartAt      time.Time  `json:"startAt"`
	EndAt        *time.Time `json:"endAt"`
	PlayableFrom time.Time  `json:"playableFrom"`
	FromStart    bool       `json:"fromStart"`
	Gaps         []struct {
		From time.Time `json:"from"`
		To   time.Time `json:"to"`
	} `json:"gaps"`
	StreamURL string `json:"streamUrl"`
	HlsURL    string `json:"hlsUrl"`
}

// TestTimeshiftPrograms は、視聴者が、バッファから再生できる番組と、それを流す URL を読めることを確認する (設計書 7.2)。
// タイムシフトのディレクトリがない tenban では、バッファを流せないので、番組を返さない。
func TestTimeshiftPrograms(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		configured bool
		want       int
	}{
		{name: "タイムシフトのディレクトリがある", configured: true, want: 1},
		{name: "タイムシフトのディレクトリがない", configured: false, want: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			opts := &graph.Options{}
			if tt.configured {
				opts.TimeshiftDir = t.TempDir()
			}
			f := newFixture(t, opts)
			f.syncEPG(t)
			now := f.clock.Now()
			exec := func(sql string, args ...any) {
				t.Helper()
				_, err := f.pool.Exec(t.Context(), sql, args...)
				require.NoError(t, err)
			}
			exec(`INSERT INTO timeshift_channels (service_id, retention_seconds, created_at, updated_at) VALUES ($1, 7200, $2, $2)`, timeshiftServiceKey, now)
			// 番組の先頭のチャンクは破棄した。2 つ目のチャンクの前に穴がある。
			exec(`INSERT INTO timeshift_chunks (id, service_id, path, size, started_at, ended_at, created_at)
				VALUES ($1, $2, 'a.m2ts', 1, $3, $4, $3), ($5, $2, 'b.m2ts', 1, $6, NULL, $6)`,
				id.New(), timeshiftServiceKey, now.Add(-30*time.Minute), now.Add(-25*time.Minute), id.New(), now.Add(-20*time.Minute))
			exec(`INSERT INTO timeshift_programs (service_id, started_at, event_id, name, ended_at) VALUES ($1, $2, 100, '番組', NULL)`,
				timeshiftServiceKey, now.Add(-40*time.Minute))

			viewer := f.as(t, "viewer", domain.RoleViewer)
			var got struct {
				Node struct {
					TimeshiftPrograms []timeshiftProgram `json:"timeshiftPrograms"`
				} `json:"node"`
			}
			require.Empty(t, viewer.query(t, timeshiftPrograms, map[string]any{varID: timeshiftServiceID()}, &got))
			require.Len(t, got.Node.TimeshiftPrograms, tt.want)
			if tt.want == 0 {
				var buffer struct {
					Node struct {
						TimeshiftBuffer *struct {
							From time.Time `json:"from"`
						} `json:"timeshiftBuffer"`
					} `json:"node"`
				}
				require.Empty(t, viewer.query(t, `query($id: ID!) { node(id: $id) { ... on Service { timeshiftBuffer { from } } } }`,
					map[string]any{varID: timeshiftServiceID()}, &buffer))
				assert.Nil(t, buffer.Node.TimeshiftBuffer)

				return
			}
			program := got.Node.TimeshiftPrograms[0]
			assert.Equal(t, timeshiftServiceID(), program.Service.ID)
			assert.Equal(t, 100, program.EventID)
			assert.Nil(t, program.EndAt)
			assert.True(t, now.Add(-40*time.Minute).Equal(program.StartAt))
			assert.True(t, now.Add(-30*time.Minute).Equal(program.PlayableFrom))
			assert.False(t, program.FromStart)
			require.Len(t, program.Gaps, 1)
			assert.True(t, now.Add(-25*time.Minute).Equal(program.Gaps[0].From))
			assert.True(t, now.Add(-20*time.Minute).Equal(program.Gaps[0].To))
			assert.Equal(t, "/internal/streams/timeshift/3273601024?from="+url.QueryEscape(program.PlayableFrom.UTC().Format(time.RFC3339Nano)), program.StreamURL)
			assert.Equal(t, "/internal/streams/timeshift/3273601024-"+strconv.FormatInt(program.PlayableFrom.UnixMicro(), 10), program.HlsURL)

			// サービスのバッファの範囲も返す。今チャンクを書いているので、終わりの途切れはない。
			var buffer struct {
				Node struct {
					TimeshiftBuffer *struct {
						From time.Time `json:"from"`
						Gaps []struct {
							From time.Time `json:"from"`
							To   time.Time `json:"to"`
						} `json:"gaps"`
						StreamURL string `json:"streamUrl"`
					} `json:"timeshiftBuffer"`
				} `json:"node"`
			}
			require.Empty(t, viewer.query(t, `query($id: ID!) { node(id: $id) { ... on Service { timeshiftBuffer { from gaps { from to } streamUrl } } } }`,
				map[string]any{varID: timeshiftServiceID()}, &buffer))
			require.NotNil(t, buffer.Node.TimeshiftBuffer)
			assert.True(t, now.Add(-30*time.Minute).Equal(buffer.Node.TimeshiftBuffer.From))
			require.Len(t, buffer.Node.TimeshiftBuffer.Gaps, 1)
			assert.True(t, now.Add(-25*time.Minute).Equal(buffer.Node.TimeshiftBuffer.Gaps[0].From))
			assert.Equal(t, "/internal/streams/timeshift/3273601024?from="+url.QueryEscape(buffer.Node.TimeshiftBuffer.From.UTC().Format(time.RFC3339Nano)),
				buffer.Node.TimeshiftBuffer.StreamURL)

			// 始まりの時刻で 1 つの番組を取得する。ない番組は NOT_FOUND。
			const one = `query($serviceId: ID!, $startAt: Time!) { timeshiftProgram(serviceId: $serviceId, startAt: $startAt) { eventId } }`
			var single struct {
				TimeshiftProgram struct {
					EventID int `json:"eventId"`
				} `json:"timeshiftProgram"`
			}
			require.Empty(t, viewer.query(t, one, map[string]any{varServiceID: timeshiftServiceID(), varStartAt: program.StartAt}, &single))
			assert.Equal(t, 100, single.TimeshiftProgram.EventID)
			assert.Equal(t, []string{codeNotFound}, viewer.query(t, one, map[string]any{varServiceID: timeshiftServiceID(), varStartAt: now}, nil))
		})
	}
}

// TestTimeshiftRemovedSeconds は、バッファと番組の途切れた区間ごとに、配信が再生の時間から除いた秒数を返すことを確認する (#3417)。
// 配信は、I フレームの間隔が 5 秒以下の途切れを、再生の時間に残す (設計書 7.2)。
func TestTimeshiftRemovedSeconds(t *testing.T) {
	t.Parallel()

	dataDir := t.TempDir()
	f := newFixture(t, &graph.Options{TimeshiftDir: t.TempDir(), DataDir: dataDir})
	f.syncEPG(t)
	now := f.clock.Now()
	base := now.Add(-10 * time.Minute)
	_, err := f.pool.Exec(t.Context(), `INSERT INTO timeshift_channels (service_id, retention_seconds, created_at, updated_at) VALUES ($1, 7200, $2, $2)`,
		timeshiftServiceKey, now)
	require.NoError(t, err)
	_, err = f.pool.Exec(t.Context(), `INSERT INTO timeshift_programs (service_id, started_at, event_id, name, ended_at) VALUES ($1, $2, 100, '番組', $3)`,
		timeshiftServiceKey, base, base.Add(302*time.Second))
	require.NoError(t, err)
	// 60 秒ずつ録り、3 秒、3 秒 (PTS は 13 秒進む)、1 分の順に途切れた。番組は最後のチャンクの途中で終わる。
	for _, chunk := range []struct{ from, pts int64 }{{0, 0}, {63, 63}, {126, 136}, {246, 256}} {
		started := base.Add(time.Duration(chunk.from) * time.Second)
		chunkID := id.New()
		_, err := f.pool.Exec(t.Context(), `INSERT INTO timeshift_chunks (id, service_id, path, size, started_at, ended_at, created_at) VALUES ($1, $2, $3, 1, $4, $5, $4)`,
			chunkID, timeshiftServiceKey, chunkID.String(), started, started.Add(time.Minute))
		require.NoError(t, err)
		var index bytes.Buffer
		writer, err := ts.NewIndexWriter(&index)
		require.NoError(t, err)
		for i := range int64(60) {
			require.NoError(t, writer.Append(ts.IndexEntry{Offset: i * 1000, PTS: (chunk.pts + i) * ts.PTSClock}))
		}
		path := filepath.Join(dataDir, kago.IndexLocation(chunkID).Path)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, index.Bytes(), 0o600))
	}

	type gaps []struct {
		RemovedSeconds float64 `json:"removedSeconds"`
	}
	var got struct {
		Node struct {
			TimeshiftBuffer struct {
				Gaps gaps `json:"gaps"`
			} `json:"timeshiftBuffer"`
			TimeshiftPrograms []struct {
				Gaps gaps `json:"gaps"`
			} `json:"timeshiftPrograms"`
		} `json:"node"`
	}
	require.Empty(t, f.as(t, "viewer", domain.RoleViewer).query(t, `query($id: ID!) { node(id: $id) { ... on Service {
		timeshiftBuffer { gaps { removedSeconds } } timeshiftPrograms { gaps { removedSeconds } } } } }`, map[string]any{varID: timeshiftServiceID()}, &got))
	removed := func(found gaps) []float64 {
		seconds := make([]float64, 0, len(found))
		for _, gap := range found {
			seconds = append(seconds, gap.RemovedSeconds)
		}

		return seconds
	}
	require.Len(t, got.Node.TimeshiftPrograms, 1)
	assert.Equal(t, []float64{0, 3, 60}, removed(got.Node.TimeshiftPrograms[0].Gaps))
	// バッファの最後の途切れは、最後のチャンクの終わりから今まで。
	assert.Equal(t, []float64{0, 3, 60, 294}, removed(got.Node.TimeshiftBuffer.Gaps))
}

// TestPromoteTimeshiftProgram は、予約を作れるユーザーが、バッファにある放送の終わった番組を録画に昇格でき、
// 録画中の録画を返して、出力するジョブを入れることを確認する (#1057、設計書 5.7)。
func TestPromoteTimeshiftProgram(t *testing.T) {
	t.Parallel()

	inserter := &lateInserter{client: nil}
	f := newFixture(t, &graph.Options{TimeshiftDir: t.TempDir(), Jobs: inserter})
	f.syncEPG(t)
	client, err := jobs.NewClient(f.pool, slog.New(slog.DiscardHandler), &jobs.Options{PollOnly: false, Workers: nil, PeriodicJobs: nil})
	require.NoError(t, err)
	inserter.client = client
	now := f.clock.Now()
	exec := func(sql string, args ...any) {
		t.Helper()
		_, err := f.pool.Exec(t.Context(), sql, args...)
		require.NoError(t, err)
	}
	exec(`INSERT INTO timeshift_channels (service_id, retention_seconds, created_at, updated_at) VALUES ($1, 7200, $2, $2)`, timeshiftServiceKey, now)
	exec(`INSERT INTO timeshift_chunks (id, service_id, path, size, started_at, ended_at, created_at) VALUES ($1, $2, 'a.m2ts', 1, $3, NULL, $3)`,
		id.New(), timeshiftServiceKey, now.Add(-time.Hour))
	// 番組表にない番組なので、mikan が記録した番組名と時間で録画を作る。
	started := now.Add(-40 * time.Minute)
	exec(`INSERT INTO timeshift_programs (service_id, started_at, event_id, name, ended_at) VALUES ($1, $2, 100, '番組', $3)`,
		timeshiftServiceKey, started, now.Add(-10*time.Minute))
	const promote = `mutation($serviceId: ID!, $startAt: Time!) {
		promoteTimeshiftProgram(serviceId: $serviceId, startAt: $startAt) { recording { name state } reservation { id } } }`
	vars := map[string]any{varServiceID: timeshiftServiceID(), varStartAt: started}

	assert.Equal(t, []string{codeForbidden}, f.as(t, "viewer", domain.RoleViewer).query(t, promote, vars, nil))

	member := f.as(t, "member", domain.RoleMember)
	var got struct {
		PromoteTimeshiftProgram struct {
			Recording *struct {
				Name  string `json:"name"`
				State string `json:"state"`
			} `json:"recording"`
			Reservation *struct {
				ID string `json:"id"`
			} `json:"reservation"`
		} `json:"promoteTimeshiftProgram"`
	}
	require.Empty(t, member.query(t, promote, vars, &got))
	require.NotNil(t, got.PromoteTimeshiftProgram.Recording)
	assert.Equal(t, "番組", got.PromoteTimeshiftProgram.Recording.Name)
	assert.Equal(t, "RECORDING", got.PromoteTimeshiftProgram.Recording.State)
	assert.Nil(t, got.PromoteTimeshiftProgram.Reservation)
	var queued int
	require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT count(*) FROM river_job WHERE kind = 'timeshift_promote'`).Scan(&queued))
	assert.Equal(t, 1, queued)

	// 番組の一覧には、出力している途中であることを出す。
	var programs struct {
		Node struct {
			TimeshiftPrograms []struct {
				Promoting bool `json:"promoting"`
			} `json:"timeshiftPrograms"`
		} `json:"node"`
	}
	require.Empty(t, member.query(t, `query($id: ID!) { node(id: $id) { ... on Service { timeshiftPrograms { promoting } } } }`,
		map[string]any{varID: timeshiftServiceID()}, &programs))
	require.Len(t, programs.Node.TimeshiftPrograms, 1)
	assert.True(t, programs.Node.TimeshiftPrograms[0].Promoting)

	// 同じ番組を出力している途中なら CONFLICT、バッファにない番組は NOT_FOUND。
	assert.Equal(t, []string{codeConflict}, member.query(t, promote, vars, nil))
	assert.Equal(t, []string{codeNotFound}, member.query(t, promote, map[string]any{varServiceID: timeshiftServiceID(), varStartAt: now}, nil))
}

// TestExtendTimeshiftWatch は、視聴者ロールのユーザーも、一時停止している間の視聴を延ばせ、視聴が続いていなければ false を返すことを確認する (#3381)。
func TestExtendTimeshiftWatch(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	f.syncEPG(t)
	const extendTimeshiftWatch = `mutation($serviceId: ID!) { extendTimeshiftWatch(serviceId: $serviceId) }`
	set := map[string]any{varServiceID: timeshiftServiceID()}
	viewer := f.as(t, "timeshift-viewer", domain.RoleViewer)
	extend := func() bool {
		var got struct {
			ExtendTimeshiftWatch bool `json:"extendTimeshiftWatch"`
		}
		require.Empty(t, viewer.query(t, extendTimeshiftWatch, set, &got))

		return got.ExtendTimeshiftWatch
	}
	_, err := f.pool.Exec(t.Context(), `INSERT INTO system_settings (id, recording_defaults, archive_retention_days, updated_at, timeshift_while_watching)
		VALUES (1, '{}', 90, $1, true) ON CONFLICT (id) DO UPDATE SET timeshift_while_watching = true`, testNow())
	require.NoError(t, err)
	assert.False(t, extend())

	_, err = f.pool.Exec(t.Context(), "INSERT INTO timeshift_watches (service_id, watching_until) VALUES ($1, $2)", timeshiftServiceKey, testNow().Add(time.Second))
	require.NoError(t, err)
	assert.True(t, extend())
	var until time.Time
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT watching_until FROM timeshift_watches").Scan(&until))
	assert.True(t, testNow().Add(timeshift.WatchLease).Equal(until), "%s", until)

	_, err = f.pool.Exec(t.Context(), "DELETE FROM sessions WHERE user_id = $1", viewer.userID)
	require.NoError(t, err)
	assert.Equal(t, []string{codeUnauthenticated}, viewer.query(t, extendTimeshiftWatch, set, nil))
}

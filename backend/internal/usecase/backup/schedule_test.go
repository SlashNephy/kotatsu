package backup_test

import (
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/backup"
)

// 定期のバックアップのファイルの名前。作成した時刻 (UTC) を名前に入れる。
const (
	firstBackup  = "kotatsu-backup-20261117T030000Z.age"
	manualBackup = "kotatsu-backup-20261117T040100Z.age"
	nextBackup   = "kotatsu-backup-20261118T040100Z.age"
)

func runJob(manual bool) *river.Job[backup.RunArgs] {
	return &river.Job[backup.RunArgs]{JobRow: new(rivertype.JobRow), Args: backup.RunArgs{Manual: manual}}
}

// listBackups は、dir の中のファイルの名前を返す。
func listBackups(t *testing.T, dir string) []string {
	t.Helper()

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}

	return names
}

func newWorker(pool *pgxpool.Pool, clk *clocktest.Fake, dir string) *backup.Worker {
	return backup.NewWorker(&backup.WorkerOptions{
		DB: pool, Store: kago.New(nil, nil), SecretKey: testSecretKey, Dir: dir, Clock: clk, Logger: slog.New(slog.DiscardHandler),
	})
}

func saveSettings(t *testing.T, pool *pgxpool.Pool, clk *clocktest.Fake, recipients []string, generations int) {
	t.Helper()

	require.NoError(t, backup.SaveSettings(t.Context(), pool, clk.Now(), &backup.Settings{
		Recipients: recipients, IntervalHours: 24, Generations: generations, UpdatedAt: nil,
	}))
}

// TestWorkerSchedule は、定期のバックアップが、公開鍵を登録したときだけ、間隔ごとに作成し、残す世代の数より古いファイルを消すことと、
// 頼まれたものは間隔を待たずに作成することを確認する (#1926)。
func TestWorkerSchedule(t *testing.T) {
	t.Parallel()

	pool := newDB(t)
	clk := clocktest.NewFake(testNow())
	dir := t.TempDir()
	// ほかの名前のファイルは、古い世代として消さない。
	require.NoError(t, os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("keep"), 0o600))
	worker := newWorker(pool, clk, dir)
	identity := newIdentity(t)

	// 公開鍵がなければ、定期のものは何もしない。
	require.NoError(t, worker.Work(t.Context(), runJob(false)))
	assert.Equal(t, []string{"notes.txt"}, listBackups(t, dir))
	_, err := backup.LatestRun(t.Context(), pool)
	require.ErrorIs(t, err, backup.ErrNoRuns)

	saveSettings(t, pool, clk, []string{identity.Recipient().String()}, 2)
	steps := []struct {
		name    string
		advance time.Duration
		manual  bool
		want    []string
	}{
		{name: "the first check writes a backup", advance: 0, manual: false, want: []string{firstBackup}},
		{name: "a check within the interval writes nothing", advance: time.Hour, manual: false, want: []string{firstBackup}},
		{name: "a manual request does not wait for the interval", advance: time.Minute, manual: true, want: []string{
			firstBackup, manualBackup,
		}},
		{name: "a check after the interval writes one and removes the oldest", advance: 24 * time.Hour, manual: false, want: []string{
			manualBackup, nextBackup,
		}},
	}
	for _, step := range steps {
		clk.Advance(step.advance)
		require.NoError(t, worker.Work(t.Context(), runJob(step.manual)), step.name)
		got := slices.DeleteFunc(listBackups(t, dir), func(name string) bool { return name == "notes.txt" })
		assert.Equal(t, step.want, got, step.name)
	}
	assert.Contains(t, listBackups(t, dir), "notes.txt")

	// 作成したファイルは、持ち主だけが読め、登録した公開鍵の秘密鍵で読める。
	path := filepath.Join(dir, nextBackup)
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	f, err := os.Open(path)
	require.NoError(t, err)
	defer f.Close()
	_, err = age.Decrypt(f, identity)
	require.NoError(t, err)

	latest, err := backup.LatestRun(t.Context(), pool)
	require.NoError(t, err)
	assert.False(t, latest.Manual)
	assert.Equal(t, nextBackup, *latest.FileName)
	assert.Equal(t, info.Size(), *latest.SizeBytes)
	assert.Nil(t, latest.Error)
}

// TestWorkerFailure は、出力する先のディレクトリがなければ、失敗を結果に残し、間隔を待たずに 1 時間後に作り直すことを確認する (#1926)。
func TestWorkerFailure(t *testing.T) {
	t.Parallel()

	pool := newDB(t)
	clk := clocktest.NewFake(testNow())
	saveSettings(t, pool, clk, []string{newIdentity(t).Recipient().String()}, 7)

	require.ErrorIs(t, newWorker(pool, clk, "").Work(t.Context(), runJob(false)), backup.ErrNoBackupDir)
	latest, err := backup.LatestRun(t.Context(), pool)
	require.NoError(t, err)
	require.NotNil(t, latest.Error)
	assert.Contains(t, *latest.Error, "backup.dir")
	assert.Nil(t, latest.FileName)

	dir := t.TempDir()
	worker := newWorker(pool, clk, dir)
	clk.Advance(30 * time.Minute)
	require.NoError(t, worker.Work(t.Context(), runJob(false)))
	assert.Empty(t, listBackups(t, dir), "a failed backup is retried an hour later")
	clk.Advance(30 * time.Minute)
	require.NoError(t, worker.Work(t.Context(), runJob(false)))
	assert.Len(t, listBackups(t, dir), 1)
}

// TestSaveSettings は、読めない公開鍵と、範囲の外の値を拒むことを確認する (#1926)。
func TestSaveSettings(t *testing.T) {
	t.Parallel()

	pool := newDB(t)
	identity := newIdentity(t)
	key := identity.Recipient().String()
	// age 1.3 までの age-keygen が既定で作った、X25519 だけの公開鍵 (age の README の例)。
	const x25519Key = "age1ql3z7hjy54pw3hyww5ayyfg7zqgvc7w3j2elw8zmrj2kg5sfn9aqmcac8p"
	many := make([]string, 0, 17)
	for range 17 {
		many = append(many, newIdentity(t).Recipient().String())
	}
	tests := []struct {
		name     string
		settings backup.Settings
		wantErr  bool
	}{
		{name: "a public key", settings: backup.Settings{Recipients: []string{key}, IntervalHours: 1, Generations: 1, UpdatedAt: nil}, wantErr: false},
		{name: "an X25519 public key", settings: backup.Settings{Recipients: []string{x25519Key}, IntervalHours: 24, Generations: 7, UpdatedAt: nil}, wantErr: false},
		{name: "a broken post-quantum public key", settings: backup.Settings{Recipients: []string{key[:len(key)-1]}, IntervalHours: 24, Generations: 7, UpdatedAt: nil}, wantErr: true},
		{name: "no public keys", settings: backup.Settings{Recipients: []string{}, IntervalHours: 720, Generations: 365, UpdatedAt: nil}, wantErr: false},
		{name: "a private key", settings: backup.Settings{Recipients: []string{identity.String()}, IntervalHours: 24, Generations: 7, UpdatedAt: nil}, wantErr: true},
		{name: "two keys in one line", settings: backup.Settings{Recipients: []string{key + "\n" + key}, IntervalHours: 24, Generations: 7, UpdatedAt: nil}, wantErr: true},
		{name: "a comment", settings: backup.Settings{Recipients: []string{"# " + key}, IntervalHours: 24, Generations: 7, UpdatedAt: nil}, wantErr: true},
		{name: "too long an interval", settings: backup.Settings{Recipients: []string{key}, IntervalHours: 721, Generations: 7, UpdatedAt: nil}, wantErr: true},
		{name: "no generations", settings: backup.Settings{Recipients: []string{key}, IntervalHours: 24, Generations: 0, UpdatedAt: nil}, wantErr: true},
		{name: "too many keys", settings: backup.Settings{Recipients: many, IntervalHours: 24, Generations: 7, UpdatedAt: nil}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := backup.SaveSettings(t.Context(), pool, testNow(), &tt.settings)
			if tt.wantErr {
				require.ErrorIs(t, err, backup.ErrInvalidSettings)
				assert.NotContains(t, err.Error(), identity.String(), "the private key must not appear in the error")

				return
			}
			require.NoError(t, err)
		})
	}
}

// TestPrune は、接頭辞と拡張子の間が作成した時刻 (UTC) の形の名前のファイルだけを世代に数え、
// ほかの名前のファイルは世代に数えず、消しもしないことを確認する (#2308)。
func TestPrune(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		files       []string
		generations int
		want        []string
	}{
		{
			name:        "removes the oldest backups beyond the generations",
			files:       []string{firstBackup, manualBackup, nextBackup},
			generations: 2,
			want:        []string{manualBackup, nextBackup},
		},
		{
			name:        "a name sorted after the times does not take a generation",
			files:       []string{firstBackup, nextBackup, "kotatsu-backup-manual.age"},
			generations: 1,
			want:        []string{"kotatsu-backup-manual.age", nextBackup},
		},
		{
			name:        "a name sorted before the times is not removed",
			files:       []string{"kotatsu-backup-(copy).age", firstBackup, nextBackup},
			generations: 1,
			want:        []string{"kotatsu-backup-(copy).age", nextBackup},
		},
		{
			name: "names that are not in the time format are not removed",
			files: []string{
				"kotatsu-backup-20261399T030000Z.age",
				"kotatsu-backup-20261117T030000.age",
				"kotatsu-backup-20261117T030000Z.age.age",
				"kotatsu-backup-20261117T030000.5Z.age",
				"kotatsu-backup-.age",
				firstBackup,
				nextBackup,
			},
			generations: 1,
			want: []string{
				"kotatsu-backup-.age",
				"kotatsu-backup-20261117T030000.age",
				"kotatsu-backup-20261117T030000Z.age.age",
				"kotatsu-backup-20261117T030000.5Z.age",
				"kotatsu-backup-20261399T030000Z.age",
				nextBackup,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			for _, name := range tt.files {
				require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte("backup"), 0o600))
			}
			require.NoError(t, backup.Prune(dir, tt.generations))
			assert.ElementsMatch(t, tt.want, listBackups(t, dir))
		})
	}
}

// TestConcurrentSettingsChanges は、設定を同時に変えても、互いの変更を消さないことを確認する。
func TestConcurrentSettingsChanges(t *testing.T) {
	t.Parallel()

	pool := newDB(t)
	clk := clocktest.NewFake(testNow())
	recorder := audit.NewRecorder(clk)
	actor := audit.System("test")
	want := make([]string, 0, 8)
	for range 8 {
		identity, err := age.GenerateHybridIdentity()
		require.NoError(t, err)
		want = append(want, identity.Recipient().String())
	}
	interval := 6

	var wg sync.WaitGroup
	for _, recipient := range want {
		wg.Go(func() {
			assert.NoError(t, backup.AddRecipient(t.Context(), pool, recorder, actor, clk.Now(), recipient))
		})
	}
	wg.Go(func() {
		assert.NoError(t, backup.UpdateSettings(t.Context(), pool, recorder, actor, clk.Now(), &backup.SettingsUpdate{
			Recipients: nil, IntervalHours: &interval, Generations: nil,
		}))
	})
	wg.Wait()

	got, err := backup.LoadSettings(t.Context(), pool)
	require.NoError(t, err)
	assert.ElementsMatch(t, want, got.Recipients)
	assert.Equal(t, interval, got.IntervalHours)
}

package graph_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/medialib"
	"github.com/SlashNephy/kotatsu/internal/usecase/auth"
	"github.com/SlashNephy/kotatsu/internal/web/graph"
)

// TestSiteSearchLibraryFiles は、ヘッダーの検索が、保存先プールを除くライブラリのファイルを、名前でまとめて探すことを確認する (#2802)。
func TestSiteSearchLibraryFiles(t *testing.T) {
	t.Parallel()

	const (
		archive, unmounted = "archive", "unmounted"
		word               = "こたつ探偵"
		// archive1 から archive3 と backup1 は、見つかるファイルの、ライブラリの名前とパス。
		archive1 = "archive:2025/こたつ探偵 第1話.ts"
		archive2 = "archive:2025/こたつ探偵 第2話.ts"
		archive3 = "archive:2025/こたつ探偵 第3話.ts"
		backup1  = "backup:こたつ探偵 第1話.m2ts"
	)
	poolDir, archiveDir, backupDir := t.TempDir(), t.TempDir(), t.TempDir()
	for dir, names := range map[string][]string{
		// 保存先プールのファイルは、録画と重なるので返さない。
		poolDir:    {"こたつ探偵 第1話.ts"},
		archiveDir: {"2025/こたつ探偵 第1話.ts", "2025/こたつ探偵 第2話.ts", "2025/こたつ探偵 第3話.ts", "2025/こたつ探偵.txt"},
		backupDir:  {"こたつ探偵 第1話.m2ts", "みかん紀行.ts"},
	} {
		for _, name := range names {
			file := filepath.Join(dir, filepath.FromSlash(name))
			require.NoError(t, os.MkdirAll(filepath.Dir(file), 0o755))
			require.NoError(t, os.WriteFile(file, []byte("ts"), 0o600))
		}
	}
	libraries := medialib.NewSet(map[string]string{poolMain: poolDir}, []string{poolMain}, map[string]string{
		archive: archiveDir, "backup": backupDir, unmounted: filepath.Join(t.TempDir(), "missing"),
	})
	f := newFixture(t, &graph.Options{Libraries: libraries})
	viewer := f.as(t, "viewer", domain.RoleViewer)

	tests := []struct {
		name  string
		query string
		first int
		// want は、見つけたファイルの、ライブラリの名前とパス。
		want        []string
		wantHasMore bool
	}{
		{
			name: "all libraries except the pools", query: word, first: 10,
			want: []string{archive1, archive2, archive3, backup1},
		},
		{name: "all words", query: "１話　こたつ", first: 10, want: []string{archive1, backup1}},
		{
			// 件数を絞るときは、1 つのライブラリで埋めず、ライブラリから 1 件ずつ選ぶ。
			name: "limited results come from every library", query: word, first: 2,
			want: []string{archive1, backup1}, wantHasMore: true,
		},
		{name: "exactly the limit", query: word, first: 4, want: []string{
			archive1, archive2, archive3, backup1,
		}},
		{name: "no match", query: "うさぎ", first: 10, want: []string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var got struct {
				SiteSearch struct {
					LibraryFiles struct {
						Hits []struct {
							Library struct {
								Name string `json:"name"`
							} `json:"library"`
							FolderNames []string `json:"folderNames"`
							Entry       struct {
								Path string `json:"path"`
							} `json:"entry"`
						} `json:"hits"`
						HasMore             bool     `json:"hasMore"`
						IncompleteLibraries []string `json:"incompleteLibraries"`
					} `json:"libraryFiles"`
				} `json:"siteSearch"`
			}
			require.Empty(t, viewer.query(t, `query($query: String!, $first: Int!) { siteSearch(query: $query) { libraryFiles(first: $first) {
				hits { library { name } folderNames entry { path } } hasMore incompleteLibraries } } }`,
				map[string]any{varQuery: tt.query, varFirst: tt.first}, &got))
			files := got.SiteSearch.LibraryFiles
			found := make([]string, 0, len(files.Hits))
			for _, hit := range files.Hits {
				found = append(found, hit.Library.Name+":"+hit.Entry.Path)
				if hit.Library.Name == archive {
					assert.Equal(t, []string{"2025"}, hit.FolderNames)
				} else {
					assert.Empty(t, hit.FolderNames)
				}
			}
			assert.Equal(t, tt.want, found)
			assert.Equal(t, tt.wantHasMore, files.HasMore)
			// マウントされていないライブラリがあっても、ほかのライブラリの結果は返し、探せなかったライブラリの名前を返す。
			assert.Equal(t, []string{unmounted}, files.IncompleteLibraries)
		})
	}
}

// fakeLibraries は、決まったライブラリを返す。
type fakeLibraries []medialib.Library

func (l fakeLibraries) Libraries(context.Context) ([]medialib.Library, error) { return l, nil }

func (l fakeLibraries) Lookup(string) (medialib.Library, bool) { return nil, false }

// fakeLibrary は、名前で探すのに delay だけかかり、語をそのまま名前にしたファイルを 1 つ返すライブラリ。
type fakeLibrary struct {
	medialib.Library

	name  string
	delay time.Duration
	// truncated は、たどる数の上限で打ち切るかどうか。
	truncated bool
}

func (l *fakeLibrary) Name() string { return l.name }

func (l *fakeLibrary) Kind() medialib.Kind { return medialib.KindFolder }

func (l *fakeLibrary) Search(ctx context.Context, _, query string, _ int) ([]*medialib.Entry, bool, error) {
	select {
	case <-time.After(l.delay):
		return []*medialib.Entry{{Name: query, Path: query}}, l.truncated, nil
	case <-ctx.Done():
		return nil, false, ctx.Err()
	}
}

// TestSiteSearchLibraryFilesSlow は、遅いライブラリを時間の上限で打ち切って、探し終えたライブラリの結果を返すことと、
// 検索を取りやめたらエラーを返すことを確認する (#2802)。どちらも、確保した枠は返す。
func TestSiteSearchLibraryFilesSlow(t *testing.T) {
	t.Parallel()

	libraries := medialib.NewSet(nil, nil, nil).WithProvider(fakeLibraries{
		&fakeLibrary{name: "slow", delay: time.Hour}, &fakeLibrary{name: "fast", delay: time.Second},
	})
	tests := []struct {
		name string
		// cancelAfter は、検索を取りやめるまでの時間。
		cancelAfter time.Duration
		wantErr     error
	}{
		{name: "time limit", cancelAfter: time.Minute},
		{name: "canceled", cancelAfter: 2 * time.Second, wantErr: context.Canceled},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(auth.WithPrincipal(t.Context(), &auth.Principal{UserID: uuid.New(), Role: domain.RoleViewer}))
				defer cancel()
				timer := time.AfterFunc(tt.cancelAfter, cancel)
				defer timer.Stop()
				slots := graph.NewSearchSlots()

				files, err := graph.SearchLibraryFiles(ctx, slots, libraries, "a.ts")
				assert.True(t, slots.Idle())
				if tt.wantErr != nil {
					require.ErrorIs(t, err, tt.wantErr)

					return
				}
				require.NoError(t, err)
				require.Len(t, files.Hits, 1)
				assert.Equal(t, "fast", files.Hits[0].Library.Name)
				assert.Equal(t, []string{"slow"}, files.IncompleteLibraries)
			})
		})
	}
}

// TestSiteSearchLibraryFilesTruncated は、件数の上限に届かずに打ち切ったライブラリを、最後まで探せなかったものとして返すことを確認する (#2802)。
func TestSiteSearchLibraryFilesTruncated(t *testing.T) {
	t.Parallel()

	libraries := medialib.NewSet(nil, nil, nil).WithProvider(fakeLibraries{&fakeLibrary{name: "huge", truncated: true}, &fakeLibrary{name: "small"}})
	ctx := auth.WithPrincipal(t.Context(), &auth.Principal{UserID: uuid.New(), Role: domain.RoleViewer})
	files, err := graph.SearchLibraryFiles(ctx, graph.NewSearchSlots(), libraries, "a.ts")
	require.NoError(t, err)
	assert.Len(t, files.Hits, 2)
	assert.False(t, files.HasMore)
	assert.Equal(t, []string{"huge"}, files.IncompleteLibraries)
}

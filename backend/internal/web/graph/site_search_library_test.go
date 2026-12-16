package graph_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/medialib"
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
			// マウントされていないライブラリがあっても、ほかのライブラリの結果は返し、探せなかったライブラリを知らせる。
			assert.Equal(t, []string{unmounted}, files.IncompleteLibraries)
		})
	}
}

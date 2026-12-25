package animerecord

import "github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"

// GroupLibraryWorks は、groupLibraryWorks をテストから使う。
func GroupLibraryWorks(rows []sqlc.AnimeWishlistEntry, mappings []sqlc.ListAnimeWorksByExternalIDsRow) []*LibraryWork {
	return groupLibraryWorks(rows, mappings)
}

// GroupWishlistSources は、groupWishlistSources をテストから使う。
func GroupWishlistSources(rows []sqlc.AnimeWishlistEntry, mappings []sqlc.ListAnimeWorksByExternalIDsRow) map[int32][]*WishlistSource {
	return groupWishlistSources(rows, mappings)
}

// ArrangeLibrary は、arrangeLibrary をテストから使う。
func ArrangeLibrary(
	works []*LibraryWork, programs []sqlc.ListAnimeLibraryProgramsRow, recordings []sqlc.ListAnimeLibraryRecordingsRow,
	recent []sqlc.ListAnimeLibraryRecentBroadcastsRow,
) []*LibraryWork {
	return arrangeLibrary(works, programs, recordings, recent)
}

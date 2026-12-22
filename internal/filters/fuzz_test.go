package filters

import (
	"testing"

	"github.com/mahcks/blockbusterr/config"
	"github.com/mahcks/blockbusterr/internal/integrations"
)

// The oracle is the user contract: all required boundaries must pass,
// an allowlisted title bypasses them, and a blocked title always loses.
func FuzzRuleCombinations(f *testing.F) {
	f.Add(uint8(87), uint8(80), uint16(10), uint16(0), uint8(0))
	f.Add(uint8(50), uint8(80), uint16(10), uint16(100), uint8(3))
	f.Fuzz(func(t *testing.T, rating, threshold uint8, votes, minVotes uint16, flags uint8) {
		r, minR := float64(rating%101)/10, float64(threshold%101)/10
		allow, block := flags&1 != 0, flags&2 != 0
		exceptions := config.TitleExceptions{}
		if allow {
			exceptions.AllowedMovieTMDBIDs = []int{42}
			exceptions.AllowedShowTVDBIDs = []int{42}
		}
		if block {
			exceptions.BlockedMovieTMDBIDs = []int{42}
			exceptions.BlockedShowTVDBIDs = []int{42}
		}
		want := !block && (allow || (r >= minR && votes >= minVotes))
		movie := MoviePassesRules(integrations.Movie{IDs: integrations.IDs{TMDB: 42}, Rating: r, Votes: int(votes)}, config.MovieFilters{MinRating: minR, MinVotes: int(minVotes)}, exceptions)
		show := ShowPassesRules(integrations.Show{IDs: integrations.IDs{TVDB: 42}, Rating: r, Votes: int(votes)}, config.ShowFilters{MinRating: minR, MinVotes: int(minVotes)}, exceptions)
		if movie.Passed != want || show.Passed != want {
			t.Fatalf("rating=%v minimum=%v votes=%d minimumVotes=%d allow=%t block=%t: movie=%+v show=%+v want=%t", r, minR, votes, minVotes, allow, block, movie, show, want)
		}
	})
}

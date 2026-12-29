package enums

import "testing"

func TestDiscoveryProviderValid(t *testing.T) {
	for _, provider := range []DiscoveryProvider{DiscoveryProviderTrakt, DiscoveryProviderTMDB, DiscoveryProviderSimkl, DiscoveryProviderStevenLu} {
		if !provider.Valid() {
			t.Fatalf("expected %q to be valid", provider)
		}
	}
	if DiscoveryProvider("other").Valid() {
		t.Fatal("unexpected provider accepted")
	}
}

func TestSourceLabelNamesEverySourceLikeThePage(t *testing.T) {
	for source, want := range map[string]string{
		"tmdb": "TMDB", "trakt": "Trakt", "simkl": "Simkl", "stevenlu": "Steven Lu",
		"mdblist": "MDBList", "letterboxd": "Letterboxd", "something-new": "something-new", "": "",
	} {
		if got := SourceLabel(source); got != want {
			t.Errorf("SourceLabel(%q) = %q, want %q", source, got, want)
		}
	}
}

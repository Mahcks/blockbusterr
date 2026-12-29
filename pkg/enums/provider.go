package enums

type DiscoveryProvider string

const (
	DiscoveryProviderTrakt DiscoveryProvider = "trakt"
	DiscoveryProviderTMDB  DiscoveryProvider = "tmdb"
	DiscoveryProviderSimkl DiscoveryProvider = "simkl"
	// DiscoveryProviderStevenLu is the public Steven Lu popular movies feed; it needs no credentials.
	DiscoveryProviderStevenLu DiscoveryProvider = "stevenlu"
)

func (provider DiscoveryProvider) Valid() bool {
	switch provider {
	case DiscoveryProviderTrakt, DiscoveryProviderTMDB, DiscoveryProviderSimkl, DiscoveryProviderStevenLu:
		return true
	default:
		return false
	}
}

// SourceLabel is how a discovery or list source is named on the page, such
// as "TMDB" for "tmdb". An unknown source is returned unchanged.
func SourceLabel(source string) string {
	switch source {
	case string(DiscoveryProviderTMDB):
		return "TMDB"
	case string(DiscoveryProviderTrakt):
		return "Trakt"
	case string(DiscoveryProviderSimkl):
		return "Simkl"
	case string(DiscoveryProviderStevenLu):
		return "Steven Lu"
	case "mdblist":
		return "MDBList"
	case "letterboxd":
		return "Letterboxd"
	default:
		return source
	}
}

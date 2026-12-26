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

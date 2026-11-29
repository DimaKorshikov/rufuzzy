package rufuzzy

const (
	// Version is the semantic version of the rufuzzy library.
	Version = "0.1.0"

	// ABIVersion is the C-ABI contract version exported by capi/librufuzzy.
	// It is only incremented on breaking C-ABI changes.
	ABIVersion = 1

	// IndexSchemaVersion is the serialized index/manifest schema version supported by this engine.
	IndexSchemaVersion = 1

	// PhoneticRulesVersion tracks backward-incompatible changes in canonical phonetic keys
	// (Russian Metaphone and cross-script EN↔RU phonetic projection).
	PhoneticRulesVersion = 1
)

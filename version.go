package rufuzzy

const (
	// Version is the semantic version of the rufuzzy library.
	Version = "0.2.0"

	// ABIVersion is the reserved C-ABI contract version for future capi/librufuzzy bindings (v0.3.0+).
	// It is only incremented on breaking C-ABI changes.
	ABIVersion = 1

	// IndexSchemaVersion is the serialized binary index schema version (RFZIDX) supported by Save/Load.
	IndexSchemaVersion = 1

	// PhoneticRulesVersion tracks backward-incompatible changes in canonical phonetic keys
	// (Russian Metaphone, legal-form stripping, and cross-script EN↔RU phonetic projection).
	PhoneticRulesVersion = 2
)
